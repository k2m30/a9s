a9s stores view configuration in `~/.a9s/views/` as per-resource YAML files (e.g., `ec2.yaml`, `s3.yaml`) — optional, sensible defaults are built-in. AWS profiles and regions are read from `~/.aws/config`. a9s code never opens `~/.aws/credentials`; authentication is delegated to the AWS SDK credential chain, which can read that file.

## View Customization

Default view config files are auto-created in `~/.a9s/views/` on first launch (one YAML file per resource type). These control which columns appear in list views and which fields show in detail views. Each generated file records a hash of every column and detail field it was generated with (`list_hashes`, `detail_hashes`). After an upgrade, a9s merges your edits with the new defaults, item by item:

| You did | The new version did | You see |
|---|---|---|
| nothing to an item | changed or removed it | the new version's item, or none |
| changed an item | anything | your item |
| removed an item | anything | it stays removed |
| added an item | anything | your item, after the item it followed |
| — | added an item | the new item |

If you reordered a section, your order is kept and a new item goes after the nearest item before it in the defaults. Comments and reformatting are not edits. An empty section (`list: {}`, `detail: []`) removes every generated item from the file; a list with no columns is shown with the built-in columns. A section you delete entirely falls back to the defaults. If you delete a section's hashes (`list_hashes` or `detail_hashes`), that section is yours and is used as written.

When a new version changes something your file takes, the first start rewrites the file with the merged result, and that rewrite does not keep your comments. Starts that change nothing leave the file byte for byte. A file without a `generated:` line is yours and is used exactly as written. Delete a file to restore its defaults on next launch.

### File Structure

Each file (e.g., `ec2.yaml`) has two optional sections:

```yaml
list:
  Name:
    width: 24
  State:
    path: State.Name
    width: 12
  Lifecycle:
    key: lifecycle
    width: 12

detail:
  - InstanceId
  - State
  - InstanceType
  - LaunchTime
  - Tags
```

**`list:`** — Ordered map of columns. Each column has:
- **`path:`** — Dot-separated field path into the AWS SDK struct (e.g., `State.Name`)
- **`key:`** — Special computed key written by the fetcher (e.g., `lifecycle` on EC2, `state`, `status`) — use instead of `path` for derived values
- **`width:`** — Column width in characters

If neither `path` nor `key` is specified, the column title is used as the field name.

**`detail:`** — List of fields shown in the detail view (press `d` on a resource). An entry is a field path string, or a map `{ path: X, label: Y }` / `{ key: X, label: Y }`.

### Finding Available Fields

A complete field reference is maintained at `~/.a9s/views_reference.yaml`, automatically updated on each launch. It lists every available field path for each resource type, generated from AWS SDK struct definitions:

```yaml
ec2:  # ec2/types.Instance
  - Architecture
  - BlockDeviceMappings[].DeviceName
  - BlockDeviceMappings[].Ebs.VolumeId
  - InstanceId
  - InstanceType
  - State.Code
  - State.Name
  ...
```

Use this file to discover paths you can add to your view configs.

### Examples

**Hide a column:** Remove it from the `list:` section.

**Reorder columns:** Reorder the entries under `list:` — YAML map order is preserved.

**Add a new column:**

```yaml
list:
  AZ:
    path: Placement.AvailabilityZone
    width: 16
```

**Change column width:**

```yaml
list:
  Name:
    width: 40
```

### Lookup Chain

View configs are loaded from two directories in order:
1. `~/.a9s/views/` — global defaults (auto-created on first run)
2. `.a9s/views/` in the current directory — per-project overrides

Per-project files overlay global ones per resource and per section: a project file's `list:` or `detail:` block replaces that block from the global file, and a block it omits is kept.

## Color Themes

a9s ships with 11 built-in color themes, extracted to `~/.a9s/themes/` on first run. Set a theme in `~/.a9s/config.yaml`:

```yaml
theme: "dracula.yaml"
```

Built-in dark themes: `tokyo-night` (default), `catppuccin-mocha`, `dracula`, `nord`, `gruvbox-dark`, `solarized-dark`.
Built-in light themes: `tokyo-night-light`, `catppuccin-latte`, `nord-light`, `gruvbox-light`, `solarized-light`.

> **Note:** Dark themes are designed for dark terminal backgrounds; light themes for light terminal backgrounds. Match your theme to your terminal for best results.

To switch themes at runtime, press `:` and type `theme`. Custom themes: copy any built-in file, edit the colors, and point your config at it. Partial themes inherit missing colors from the default (Tokyo Night Dark). `NO_COLOR` forces monochrome regardless of theme — see the [Environment Variables wiki page](https://github.com/k2m30/a9s/wiki/Environment-Variables).
