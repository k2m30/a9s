// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	cwlogstypes "github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// maxLogScanCalls caps the FilterLogEvents calls one newestLogEvents read
// makes per source. CloudWatch Logs answers a page with no events and a
// NextToken when a call runs out of search time before the window is done,
// so an event count alone never stops a read over a large, quiet group.
const maxLogScanCalls = 100

// newestLogFirstSpan is the width of the first window newestLogEvents reads
// back from its end; each further window doubles it.
const newestLogFirstSpan = 5 * time.Minute

// logSource is one place a view's lines are written: a log group, narrowed to
// the streams under streamPrefix, or to the named streams, and to the events
// matching pattern, when set. region is the Region the group is read in, ""
// for the session's.
type logSource struct {
	api          CWLogsFilterLogEventsAPI
	region       string
	group        string
	streamPrefix string
	streams      []string
	pattern      string
}

// sourcedLogEvent is an event with the log group, and the Region when not
// the session's, it was read from.
type sourcedLogEvent struct {
	cwlogstypes.FilteredLogEvent
	region string
	group  string
}

// logCursor is where a newestLogEvents read starts: the newest millisecond it
// reads and the width of its first window (0 for newestLogFirstSpan), and the
// oldest millisecond of the list's window (start, 0 for none), fixed when the
// list opens so Load More pressed later reaches the same oldest events.
//
// The sources share the millisecond end in turn: the ones before source have
// none of it left, and source is inside it when resume, its FilterLogEvents
// NextToken there, is set. So a millisecond too large for one read is
// continued, not started over. Load More carries the cursor as "<end>",
// "<end>/<span>" or "<end>/<span>/<source>/<resume>", after "<start>," when
// start is set.
type logCursor struct {
	start, end, span int64
	source           int
	resume           string
}

func (c logCursor) String() string {
	lower := ""
	if c.start != 0 {
		lower = strconv.FormatInt(c.start, 10) + ","
	}
	switch {
	case c.resume != "" || c.source != 0:
		return fmt.Sprintf("%s%d/%d/%d/%s", lower, c.end, c.span, c.source, c.resume)
	case c.span != 0:
		return fmt.Sprintf("%s%d/%d", lower, c.end, c.span)
	}
	return lower + strconv.FormatInt(c.end, 10)
}

// parseLogCursor reads a Load More token back, or for "" opens a list at now
// whose window reaches lookback into the past (0 for no lower edge).
func parseLogCursor(continuationToken string, lookback time.Duration) (logCursor, error) {
	if continuationToken == "" {
		now := time.Now()
		c := logCursor{end: now.UnixMilli()}
		if lookback > 0 {
			c.start = now.Add(-lookback).UnixMilli()
		}
		return c, nil
	}
	var c logCursor
	var err error
	position := continuationToken
	if lower, rest, ok := strings.Cut(continuationToken, ","); ok && !strings.Contains(lower, "/") {
		c.start, err = strconv.ParseInt(lower, 10, 64)
		position = rest
	}
	parts := strings.SplitN(position, "/", 4)
	if err == nil {
		c.end, err = strconv.ParseInt(parts[0], 10, 64)
	}
	if err == nil && len(parts) > 1 {
		c.span, err = strconv.ParseInt(parts[1], 10, 64)
	}
	if err == nil && len(parts) == 4 {
		c.source, err = strconv.Atoi(parts[2])
		c.resume = parts[3]
	}
	if err != nil || c.start < 0 || c.span < 0 || c.source < 0 || len(parts) == 3 {
		return logCursor{}, fmt.Errorf("continuation token %q is not a log read position", continuationToken)
	}
	return c, nil
}

// logScan is what one newestLogEvents read may still spend and has spent.
type logScan struct {
	calls    int       // of the source being read
	until    time.Time // the end of its share of the read's time; zero for none
	answered bool      // a call of any source was answered
	ended    error     // what stopped the scan when a9s had no more time for it
}

// spent reports whether the source being read has used its calls or its time.
// It always gets one call.
func (s *logScan) spent() bool {
	return s.calls >= maxLogScanCalls || s.calls > 0 && !s.until.IsZero() && !time.Now().Before(s.until)
}

// outOfTime reports whether err is a call a9s itself had no more time for: it
// has no place in the request quota before ctx's deadline, or the deadline cut
// it. A paged log read ends there with the pages it holds. Any other error is
// the call's own, whether ctx has ended since or not.
func outOfTime(ctx context.Context, err error) bool {
	return isQuotaRefusal(err) || errors.Is(err, context.DeadlineExceeded) && errors.Is(ctx.Err(), context.DeadlineExceeded)
}

// newestLogEvents returns the newest n events of sources with a timestamp in
// [cur.start, cur.end] (epoch milliseconds), newest first, and by source
// within a millisecond.
//
// FilterLogEvents answers oldest-first, so the first pages of a window hold
// its oldest events. Each source is read back from cur.end in windows of
// doubling width, each window whole, until it holds n events: every event in
// a window not yet read is older than every event already held. Across
// sources, an event is kept only when it comes before every event another
// source left unread. Events sharing the millisecond at the cut are all
// dropped, or all kept when they are the only ones left, so the next read
// never splits them.
//
// next is the Load More token for the read that continues where this one
// stopped, or "" when nothing in [cur.start, cur.end] is left unread. It always
// moves: past the cut, past what was read, to a narrower first window when a
// window did not fit the read, or further into a millisecond that did not fit
// it. A read that ctx leaves no time for ends the same way; it is an error
// only when it could not move. Each source gets a share of the time, so one
// large, quiet source does not leave the newest events of the others unread.
func newestLogEvents(ctx context.Context, sources []logSource, cur logCursor, n int) (events []sourcedLogEvent, next string, err error) {
	start := cur.start
	eventTime := func(e sourcedLogEvent) int64 { return aws.ToInt64(e.Timestamp) }
	read := make([][]sourcedLogEvent, len(sources))
	unread := logCursor{end: start - 1}
	var scan logScan
	for i, src := range sources {
		from := cur
		switch {
		case i < cur.source:
			from.end--
			fallthrough
		case i > cur.source:
			if from.resume != "" {
				from.resume, from.span = "", 0
			}
		}
		scan.calls, scan.until = 0, time.Time{}
		if deadline, ok := ctx.Deadline(); ok {
			scan.until = time.Now().Add(time.Until(deadline) / time.Duration(len(sources)-i))
		}
		var frontier logCursor
		read[i], frontier, err = readNewest(ctx, src, start, from, n, &scan)
		if err != nil {
			return nil, "", err
		}
		frontier.source = i
		switch {
		case frontier.end > unread.end:
			unread = frontier
		case frontier.end == unread.end && unread.resume == "" && frontier.span != 0:
			unread.span = min(cmp.Or(unread.span, frontier.span), frontier.span)
		}
	}
	for i := range sources {
		for _, e := range read[i] {
			if at := eventTime(e); i == unread.source || at > unread.end || at == unread.end && i < unread.source {
				events = append(events, e)
			}
		}
	}
	slices.SortStableFunc(events, func(a, b sourcedLogEvent) int { return cmp.Compare(eventTime(b), eventTime(a)) })
	if len(events) > n {
		cut := n
		if boundary := eventTime(events[n-1]); eventTime(events[n]) == boundary {
			cut = slices.IndexFunc(events, func(e sourcedLogEvent) bool { return eventTime(e) == boundary })
			if cut == 0 {
				cut = slices.IndexFunc(events, func(e sourcedLogEvent) bool { return eventTime(e) < boundary })
				if cut < 0 {
					cut = len(events)
				}
			}
		}
		if cut < len(events) {
			events = events[:cut]
			unread = logCursor{end: eventTime(events[cut-1]) - 1}
		}
	}
	if unread.end >= start {
		unread.start = start
		next = unread.String()
	}
	if scan.ended != nil && (!scan.answered || len(events) == 0 && next == cur.String()) {
		return nil, "", scan.ended
	}
	return events, next, nil
}

// readNewest reads one source back from cur until it holds n events, reaches
// start, or has spent its scan. frontier is where its unread range ends. A
// window that does not fit is left unread, and the frontier names it with a
// quarter of its width, so the next read tries a window that fits. A single
// millisecond that alone does not fit keeps what was read of it, and the
// frontier carries the NextToken to continue it with.
func readNewest(ctx context.Context, src logSource, start int64, cur logCursor, n int, scan *logScan) (events []sourcedLogEvent, frontier logCursor, err error) {
	span := cur.span
	if span == 0 {
		span = newestLogFirstSpan.Milliseconds()
	}
	hi, resume := cur.end, cur.resume
	if resume != "" {
		span = 1
	}
	for hi >= start && len(events) < n {
		lo := max(start, hi-span+1)
		before := scan.calls
		window, cursor, whole, err := readLogWindow(ctx, src, lo, hi, resume, scan)
		switch {
		case err != nil:
			return nil, logCursor{}, err
		case !whole && scan.calls == before:
			return events, logCursor{end: hi, span: span, resume: resume}, nil
		case !whole && hi > lo:
			return events, logCursor{end: hi, span: max(1, (hi-lo+1)/4)}, nil
		}
		for _, e := range window {
			events = append(events, sourcedLogEvent{FilteredLogEvent: e, region: src.region, group: src.group})
		}
		if !whole {
			return events, logCursor{end: hi, span: 1, resume: cursor}, nil
		}
		resume = ""
		hi = lo - 1
		span *= 2
	}
	return events, logCursor{end: hi}, nil
}

// readLogWindow reads the events of src in [lo, hi], from the FilterLogEvents
// NextToken resume when set. whole is false when the scan was spent or out of
// time first, and cursor is then the NextToken to continue with; events holds
// what was read either way.
func readLogWindow(ctx context.Context, src logSource, lo, hi int64, resume string, scan *logScan) (events []cwlogstypes.FilteredLogEvent, cursor string, whole bool, err error) {
	input := &cloudwatchlogs.FilterLogEventsInput{
		LogGroupName: aws.String(src.group),
		StartTime:    aws.Int64(lo),
		EndTime:      aws.Int64(hi),
	}
	if src.pattern != "" {
		input.FilterPattern = aws.String(src.pattern)
	}
	if src.streamPrefix != "" {
		input.LogStreamNamePrefix = aws.String(src.streamPrefix)
	}
	if len(src.streams) > 0 {
		input.LogStreamNames = src.streams
	}
	if resume != "" {
		input.NextToken = aws.String(resume)
	}
	for !scan.spent() {
		out, err := src.api.FilterLogEvents(ctx, input)
		if outOfTime(ctx, err) {
			scan.ended = err
			break
		}
		if err != nil {
			return nil, "", false, err
		}
		scan.calls++
		scan.answered = true
		events = append(events, out.Events...)
		if aws.ToString(out.NextToken) == "" {
			return events, "", true, nil
		}
		input.NextToken = out.NextToken
	}
	return events, aws.ToString(input.NextToken), false, nil
}

// logReadPagination describes a page of rows built from a read that stopped
// at next: truncated, with Load More resuming there, while older events remain.
func logReadPagination(rows int, next string) *resource.PaginationMeta {
	totalHint := rows
	if next != "" {
		totalHint = -1
	}
	return &resource.PaginationMeta{IsTruncated: next != "", NextToken: next, TotalHint: totalHint, PageSize: rows}
}
