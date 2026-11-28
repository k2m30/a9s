// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import "time"

// lambdaRuntimeDeprecation maps a Lambda runtime identifier to its AWS
// deprecation date: the "Supported runtimes" table of
// https://docs.aws.amazon.com/lambda/latest/dg/lambda-runtimes.html and the
// "Deprecated runtimes" table of
// https://docs.aws.amazon.com/lambda/latest/dg/runtime-support-policy.html.
// No Lambda API reports these dates, so this table is the listing the
// version-support rule reads; runtimes AWS lists as "Not scheduled" are
// absent. scripts/check-deps-current.sh reads the entries
// below line by line and compares them with both pages.
var lambdaRuntimeDeprecation = map[string]time.Time{ //nolint:gochecknoglobals // static catalog: intentional package-level var
	"provided.al2":    lambdaRuntimeDate(2026, 7, 31),
	"nodejs20.x":      lambdaRuntimeDate(2026, 4, 30),
	"ruby3.2":         lambdaRuntimeDate(2026, 3, 31),
	"python3.9":       lambdaRuntimeDate(2025, 12, 15),
	"nodejs18.x":      lambdaRuntimeDate(2025, 9, 1),
	"dotnet6":         lambdaRuntimeDate(2024, 12, 20),
	"python3.8":       lambdaRuntimeDate(2024, 10, 14),
	"nodejs16.x":      lambdaRuntimeDate(2024, 6, 12),
	"dotnet7":         lambdaRuntimeDate(2024, 5, 14),
	"java8":           lambdaRuntimeDate(2024, 1, 8),
	"go1.x":           lambdaRuntimeDate(2024, 1, 8),
	"provided":        lambdaRuntimeDate(2024, 1, 8),
	"ruby2.7":         lambdaRuntimeDate(2023, 12, 7),
	"nodejs14.x":      lambdaRuntimeDate(2023, 12, 4),
	"python3.7":       lambdaRuntimeDate(2023, 12, 4),
	"dotnetcore3.1":   lambdaRuntimeDate(2023, 4, 3),
	"nodejs12.x":      lambdaRuntimeDate(2023, 3, 31),
	"python3.6":       lambdaRuntimeDate(2022, 7, 18),
	"dotnet5.0":       lambdaRuntimeDate(2022, 5, 10),
	"dotnetcore2.1":   lambdaRuntimeDate(2022, 1, 5),
	"nodejs10.x":      lambdaRuntimeDate(2021, 7, 30),
	"ruby2.5":         lambdaRuntimeDate(2021, 7, 30),
	"python2.7":       lambdaRuntimeDate(2021, 7, 15),
	"nodejs8.10":      lambdaRuntimeDate(2020, 3, 6),
	"nodejs4.3":       lambdaRuntimeDate(2020, 3, 5),
	"nodejs4.3-edge":  lambdaRuntimeDate(2020, 3, 5),
	"nodejs6.10":      lambdaRuntimeDate(2019, 8, 12),
	"dotnetcore1.0":   lambdaRuntimeDate(2019, 6, 27),
	"dotnetcore2.0":   lambdaRuntimeDate(2019, 5, 30),
	"nodejs":          lambdaRuntimeDate(2016, 8, 30),
	"nodejs26.x":      lambdaRuntimeDate(2029, 4, 30),
	"nodejs24.x":      lambdaRuntimeDate(2028, 4, 30),
	"nodejs22.x":      lambdaRuntimeDate(2027, 5, 30),
	"python3.15":      lambdaRuntimeDate(2029, 6, 30),
	"python3.14":      lambdaRuntimeDate(2029, 6, 30),
	"python3.13":      lambdaRuntimeDate(2029, 6, 30),
	"python3.12":      lambdaRuntimeDate(2028, 10, 31),
	"python3.11":      lambdaRuntimeDate(2027, 6, 30),
	"python3.10":      lambdaRuntimeDate(2026, 10, 31),
	"java25":          lambdaRuntimeDate(2029, 6, 30),
	"java21":          lambdaRuntimeDate(2029, 6, 30),
	"java17.al2023":   lambdaRuntimeDate(2029, 6, 30),
	"java11.al2023":   lambdaRuntimeDate(2029, 6, 30),
	"java8.al2023":    lambdaRuntimeDate(2029, 6, 30),
	"java17":          lambdaRuntimeDate(2027, 6, 30),
	"java11":          lambdaRuntimeDate(2027, 6, 30),
	"java8.al2":       lambdaRuntimeDate(2027, 6, 30),
	"dotnet10":        lambdaRuntimeDate(2028, 11, 14),
	"dotnet9":         lambdaRuntimeDate(2026, 11, 10),
	"dotnet8":         lambdaRuntimeDate(2026, 11, 10),
	"ruby4.0":         lambdaRuntimeDate(2029, 3, 31),
	"ruby3.4":         lambdaRuntimeDate(2028, 3, 31),
	"ruby3.3":         lambdaRuntimeDate(2027, 3, 31),
	"provided.al2023": lambdaRuntimeDate(2029, 6, 30),
}

func lambdaRuntimeDate(year, month, day int) time.Time {
	return time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
}

// isDeprecatedLambdaRuntime is the version-support rule over the table: a
// runtime the table does not list is one AWS has scheduled no date for, so it
// is never deprecated.
func isDeprecatedLambdaRuntime(runtime string, now time.Time) bool {
	return versionSupportIn(lambdaRuntimeDeprecation, nil, runtime, func(date time.Time) bool { return !now.Before(date) }) == versionEnded
}
