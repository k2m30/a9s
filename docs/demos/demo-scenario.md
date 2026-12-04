# a9s Demo Recording Scenario

The recording runs in `--demo` mode with synthetic fixture data. It needs no AWS credentials.
The GIF starts and ends on the main menu, so it loops without a seam.
The launch command is hidden. The recording starts inside the app.

Source files:

- `docs/demos/demo.tape` — the VHS key sequence and sleeps. It writes `docs/demos/demo-raw.gif`.
- `docs/demos/add-overlays.sh` — adds the caption overlays with ffmpeg and writes `docs/demos/demo.gif`.

The two files are the source of truth for keys and timings. This document describes the acts.
The overlay times below come from `add-overlays.sh`. The full GIF is about 75 seconds long.

---

## Terminal Setup

- Terminal size: 120x35 (wide enough for tables, tall enough for context)
- Font: SF Mono or JetBrains Mono, 14pt
- Theme: dark background (matches Tokyo Night)
- VHS `Hide` is used during launch. The recording starts after the app is ready.

---

## Script

### Act 1: Main Menu and the attention filter

| Action | What the viewer sees |
|--------|----------------------|
| (already in app) | Main menu: header `a9s vX.Y.Z  demo:us-east-1`, categorized resource list with counts |
| Press `Down` x3 | Cursor moves through the menu |
| Press `Ctrl+Z` | Menu shows only the types that have rows with findings |
| Press `Ctrl+Z` | Full menu again |
| Press `Up` x3 | Cursor back on EC2 |

**Overlays:**

- "70 resource types + Cost Explorer" / "Up / Down  navigate" (0.5-5.5s)
- "Spot issues instantly" / "Ctrl+Z  show only resources with findings" (6.2-8.8s)

### Act 2: EC2 Instances — List View

| Action | What the viewer sees |
|--------|----------------------|
| Press `Enter` on EC2 | EC2 instance list |
| Press `Down` x2 | Cursor moves down the rows |
| Type `/web` | Filter narrows the list to instances that match "web" |
| Press `Esc` | Filter cleared, full list back |

**Overlays:**

- "EC2 Instances" / "Enter  open resource list" (11.6-15.1s)
- "Filter resources instantly" / "/  search  \|  Esc  clear" (15.6-22.1s)

### Act 3: EC2 Detail + YAML

| Action | What the viewer sees |
|--------|----------------------|
| Press `d` | Detail view of the selected instance |
| Press `Down` x3 | Scroll through the detail fields |
| Press `y` | YAML view of the full API response, syntax-colored |
| Press `Esc` x3 | Back: YAML → detail → list → menu |

**Overlays:**

- "Detail View -- all fields" / "d  detail  \|  Down  scroll" (23.1-27.1s)
- "Full YAML -- raw AWS API response" / "y  yaml view" (27.6-31.6s)

### Act 4: Related Resources

| Action | What the viewer sees |
|--------|----------------------|
| Press `Enter` on EC2 | EC2 list again |
| Press `Down`, then `d` | Detail of an instance. The related panel shows in the right column. |
| Press `Tab` | Focus moves to the related panel |
| Press `Down` x3 | Cursor moves through the related types |
| Press `Enter` | List of the related resources |
| Press `Esc` x3 | Back to the main menu |

The related panel opens automatically when the terminal is wide enough. `r` hides or shows it.

**Overlays:**

- "Related Resources" / "Tab  focus  \|  Down  browse" (37.6-44.1s)
- "Navigate to related resource" / "Enter  jump to resource" (44.6-47.3s)

### Act 5: S3 Drill-Down

| Action | What the viewer sees |
|--------|----------------------|
| Type `:s3` + Enter | Command mode jump to the bucket list |
| Press `Enter` | Object list of the bucket (folders and files): Key, Size, Storage Class, Last Modified |
| Press `Esc` x2 | Back to buckets, back to the main menu |

**Overlays:**

- "S3 Buckets" / ":s3  jump to any service" (52.6-55.6s)
- "Drill into bucket objects" / "Enter  child view" (56.1-59.1s)

### Act 6: Quick Tour + Return to Menu

| Action | What the viewer sees |
|--------|----------------------|
| Type `:lambda` + Enter | Lambda functions |
| Type `:rds` + Enter | RDS DB instances with status colors |
| Press `Esc` | Back to the main menu, the same frame as the start (loop point) |

**Overlays:**

- "Lambda Functions" / ":lambda  jump to service" (62.6-67.6s)
- "RDS Databases" / ":rds  jump to service" (68.1-72.6s)

---

## Key Features Demonstrated

1. **Categorized main menu** — organized by AWS service category
2. **Attention filter** — `Ctrl+Z` shows only what has findings
3. **Arrow key navigation** — Up/Down + Enter/Esc (vim keys also work but are not shown)
4. **Status colors** — row colors come from the findings on each row
5. **Filtering** — `/web` narrows the results in real time
6. **Detail view** — structured key-value display
7. **YAML view** — syntax-colored full API response
8. **Related resources** — cross-service connections with navigation
9. **S3 drill-down** — bucket → objects hierarchy
10. **Command mode** — `:s3`, `:lambda`, `:rds` to jump anywhere

## Resources Shown

| Resource | View | Why |
|----------|------|-----|
| EC2 | List + Detail + YAML + Related | Core resource, shows all four views |
| S3 | List + Drill-down | Bucket → object navigation |
| Lambda | List | Shows the compute category |
| RDS | List | Shows the database category with status colors |

## Overlay Captions (12 total, two lines each)

| Act | Description line | Key hint line | Timing |
|-----|------------------|---------------|--------|
| 1a | 70 resource types + Cost Explorer | Up / Down  navigate | 0.5-5.5s |
| 1b | Spot issues instantly | Ctrl+Z  show only resources with findings | 6.2-8.8s |
| 2a | EC2 Instances | Enter  open resource list | 11.6-15.1s |
| 2b | Filter resources instantly | /  search  \|  Esc  clear | 15.6-22.1s |
| 3a | Detail View -- all fields | d  detail  \|  Down  scroll | 23.1-27.1s |
| 3b | Full YAML -- raw AWS API response | y  yaml view | 27.6-31.6s |
| 4a | Related Resources | Tab  focus  \|  Down  browse | 37.6-44.1s |
| 4b | Navigate to related resource | Enter  jump to resource | 44.6-47.3s |
| 5a | S3 Buckets | :s3  jump to any service | 52.6-55.6s |
| 5b | Drill into bucket objects | Enter  child view | 56.1-59.1s |
| 6a | Lambda Functions | :lambda  jump to service | 62.6-67.6s |
| 6b | RDS Databases | :rds  jump to service | 68.1-72.6s |

## Fixture Coverage

Every resource type has demo fixtures in `core/demo/fixtures/` (one file per service, for example `ec2.go`, `s3.go`), served through the typed fakes in `core/demo/fakes/`.
The fixtures refer to each other, so the related panel of an EC2 instance shows non-zero counts.
`go run ./cmd/democount` prints the row count of every type in demo mode.
