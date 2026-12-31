// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// checkEBSEC2 returns the EC2 instances this volume is attached to (Pattern F).
func checkEBSEC2(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	attachedTo := res.Fields["attached_to"]
	if attachedTo == "" {
		return foundNone("ec2", "attachedTo")
	}
	return namedRelated(ctx, clients, cache, "ec2", splitCSV(attachedTo))
}

// checkEBSSnap searches the ebs-snap cache for snapshots of this volume (Pattern C).
func checkEBSSnap(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	volID := res.ID
	if volID == "" {
		return keyMissing("ebs-snap", "volID")
	}

	snapList, truncated, err := relatedResourcesFor(ctx, clients, cache, "ebs-snap")
	if err != nil {
		return ReadFailed("ebs-snap", err)
	}
	if snapList == nil {
		return NotRead("ebs-snap")
	}

	var ids []string
	for _, r := range snapshotsOfVolume(snapList, volID) {
		ids = append(ids, r.ID)
	}
	return relatedResultTrunc("ebs-snap", ids, truncated)
}

// checkEBSKMS returns the KMS key used to encrypt this volume (Pattern F).
func checkEBSKMS(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	vol, ok := assertStruct[ec2types.Volume](res.RawStruct)
	if !ok {
		return NotRead("kms")
	}
	if vol.KmsKeyId == nil || *vol.KmsKeyId == "" {
		return foundNone("kms", "vol.KmsKeyId")
	}
	return namedByRegion(ctx, clients, cache, "kms", []string{*vol.KmsKeyId})
}

// checkEBSAlarm searches the alarm cache for alarms with a VolumeId dimension
// matching this volume.
func checkEBSAlarm(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	return alarmIDsByDimension(ctx, clients, cache, "ebs", res)
}

// checkEBSCFN matches the volume's aws:cloudformation:stack-name tag to a
// CFN stack in the cache. Pattern C — Volume.Tags is populated from
// DescribeVolumes.
func checkEBSCFN(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	vol, ok := assertStruct[ec2types.Volume](res.RawStruct)
	if !ok {
		return NotRead("cfn")
	}
	stackName := ""
	for _, tag := range vol.Tags {
		if tag.Key != nil && *tag.Key == "aws:cloudformation:stack-name" && tag.Value != nil {
			stackName = *tag.Value
			break
		}
	}
	if stackName == "" {
		return foundNone("cfn", "stackName")
	}

	cfnList, truncated, err := relatedResourcesFor(ctx, clients, cache, "cfn")
	if err != nil {
		return ReadFailed("cfn", err)
	}
	if cfnList == nil {
		return NotRead("cfn")
	}

	var ids []string
	for _, cfnRes := range cfnList {
		if cfnRes.ID == stackName || cfnRes.Name == stackName || cfnRes.Fields["stack_name"] == stackName {
			ids = append(ids, cfnRes.ID)
			continue
		}
		rawCFN, cfnOk := assertStruct[cfntypes.Stack](cfnRes.RawStruct)
		if cfnOk && rawCFN.StackName != nil && *rawCFN.StackName == stackName {
			ids = append(ids, cfnRes.ID)
		}
	}
	return relatedResultTrunc("cfn", ids, truncated)
}

// checkEBSBackup reports the backup plans that cover this volume, through
// BackupPlanCovers with the ARN the coverage join builds and the volume's own
// tags, and the plans that cover an instance it is attached to: "when backing
// up an Amazon EC2 instance, AWS Backup takes a snapshot of the root Amazon
// EBS storage volume, the launch configurations, and all associated EBS
// volumes" (https://docs.aws.amazon.com/aws-backup/latest/devguide/working-with-supported-services.html).
func checkEBSBackup(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	volID := res.ID
	if volID == "" {
		return unreadZero(res, foundNone("backup", "volID"))
	}
	backupList, truncated, err := relatedResourcesFor(ctx, clients, cache, "backup")
	if err != nil {
		return ReadFailed("backup", err)
	}
	if backupList == nil {
		return NotRead("backup")
	}

	var instances []resource.Resource
	var instOpen gaps
	var instErr error
	if vol, _ := assertStruct[ec2types.Volume](res.RawStruct); len(vol.Attachments) > 0 {
		instances, instOpen, instErr = FetchRelatedTarget(ctx, clients, cache, "ec2")
	}
	arnOf := func(kind, id string) string { return sessionEC2ARN(ctx, clients, kind, id) }
	reads := []relatedRead{{gaps: append(instOpen, failedBeside(instErr)...)}}
	for _, t := range ebsBackupTargets(arnOf, instances, res) {
		reads = append(reads, readOf(backupPivot(backupList, truncated, t)))
	}
	return unreadZeroScanned(res, len(backupList), relatedAnswer("backup", joinReads(reads...)))
}

// ebsBackupTargets is what a backup selection is evaluated against for a
// volume, for the backup pivot and the coverage finding alike: the volume, by
// its ARN and its own tags, and each instance it is attached to, by the
// instance's ARN and the tags instances holds for it. arnOf builds an EC2 ARN
// in the session's account and Region, "" when either is unknown.
func ebsBackupTargets(arnOf func(kind, id string) string, instances []resource.Resource, res resource.Resource) []backupTarget {
	volumeID := res.Fields["volume_id"]
	if volumeID == "" {
		volumeID = res.ID
	}
	tags, tagsKnown := ebsVolumeTags(res)
	self := backupTarget{arn: arnOf("volume", volumeID), tags: tags}
	switch {
	case self.arn == "":
		self.unread = CheckOwnAccountUnknown
	case !tagsKnown:
		self.unread = "DescribeVolumes"
	}
	targets := []backupTarget{self}
	vol, _ := assertStruct[ec2types.Volume](res.RawStruct)
	for _, a := range vol.Attachments {
		id := aws.ToString(a.InstanceId)
		if id == "" {
			continue
		}
		t := backupTarget{arn: arnOf("instance", id), unread: "DescribeInstances"}
		if i := slices.IndexFunc(instances, func(r resource.Resource) bool { return r.ID == id }); i >= 0 {
			if inst, ok := assertStruct[ec2types.Instance](instances[i].RawStruct); ok {
				tags := make(map[string]string, len(inst.Tags))
				for _, tag := range inst.Tags {
					tags[aws.ToString(tag.Key)] = aws.ToString(tag.Value)
				}
				t = t.withTags(tags, nil)
			}
		}
		targets = append(targets, t)
	}
	return targets
}
