# huego

A Philips Hue CLI backed by the bridge's local CLIP v2 REST API — no cloud
account, no Hue app. Setup may ask Philips's discovery service once where the
bridge is; everything after that talks to the bridge directly.

huego is a single static binary that starts in milliseconds, so it suits
keybindings, status bars, scripts, and AI agents alike: every command has
`--json` output, failures have distinct exit codes and JSON error objects,
and live changes stream from the bridge's event stream.

## Install

Download the archive for your OS/arch from the
[latest release](https://github.com/mathisarends/huego/releases/latest),
extract it, and put `huego` (or `huego.exe`) on your `PATH`. Or build from
source:

```sh
go install github.com/mathisarends/huego@latest
```

## Setup

```sh
huego setup                      # find the bridge via discovery.meethue.com
huego setup --ip 192.168.1.20    # or skip discovery
```

Press the link button on the bridge when asked; setup waits up to 60 seconds
for it, then saves the bridge address and application key to
`~/.config/huego/bridge.json` (`%AppData%\huego` on Windows). Progress goes to
stderr and the result to stdout, so `huego setup --ip … --json` can be
scripted.

`HUEGO_BRIDGE_IP`, `HUEGO_APP_KEY`, and `HUEGO_CLIENT_KEY` — as environment
variables or in a `.env` file in the working directory (see `.env.example`) —
override the saved values. `HUEGO_CONFIG_DIR` moves the config directory.

## Commands

| Command | Subcommands |
| ------- | ----------- |
| `light`, `room`, `zone` | `list`, `get`, `update`, `identify` |
| `home` | `get`, `update`, `identify` for the whole bridge |
| `scene` | `list`, `get`, `create`, `update`, `activate`, `delete` |
| `smart-scene` | `list [--group GROUP]`, `get`, `update <target> --active BOOL` |
| `automation` | `list`, `get`, `update <target> --enabled BOOL` |
| `device` | `list`, `get`, `update <device> --sensors-enabled BOOL` — product, model, firmware, connectivity, battery, services |
| `sensor` | `list [--type …]`, `get <sensor-id>`, `update <sensor-id> --enabled BOOL` |
| `bridge` | `get` — bridge ID, address, model, firmware, time zone |
| `events` | stream live changes, `--type` to filter |
| `api` | raw CLIP v2 request for anything without a dedicated command |
| `setup` | find a bridge and register huego with it |
| `completion` | shell completion script for bash, zsh, fish, or PowerShell |

### Updating live lights

Use `update <target>` for a light, room, or zone. Use `home update` for the
whole bridge. Combine the settings in one command for a single bridge write.
Rooms, zones, and the home act through their grouped light.

| Flag | Meaning |
| ---- | ------- |
| `--on`, `--off`, `--toggle` | Choose one power operation. Toggle reads the current state first. |
| `-b, --brightness PERCENT` | Set brightness from 0 to 100. Zero turns the lights off. |
| `--brightness-delta POINTS` | Change brightness by a signed step, from -100 to 100. Dimming stops at the minimum. |
| `--color COLOR`, `--temperature KELVIN` | Choose a named color, hex RGB, or white temperature (2000-6536 K). |
| `--effect NAME` | Individual lights support effects listed by `light get`. Use `none` to stop. |
| `-t, --transition SECONDS` | Fade to the requested settings over this duration. |

Positive brightness, brightening, color and temperature also turn the lights
on unless you specify a power operation. Use `identify` to make the lights breathe.

`<target>` is a UUID or a full name; matching ignores case and surrounding
spaces but never guesses. Scenes and smart scenes also accept
`<room or zone>/<name>`, since every room tends to have a "Relax". Shell
completion fills in names from the bridge, for arguments and for `--group`.

```sh
huego light update "Desk Lamp" --color "#ff8800" --brightness 60 --transition 2
huego light update "Desk Lamp" --effect candle
huego room update Kitchen --brightness-delta -20
huego home update --off --transition 3
huego scene activate Office/Relax --dynamic
huego sensor list --type temperature
huego sensor update "$sensor_id" --enabled false
huego device update "Hallway sensor" --sensors-enabled false
huego api get light/<id>
huego smart-scene update "Office/Natural light" --active true
huego automation update "Weekday wake-up" --enabled false
huego api get behavior_instance/<id>
```

### Creating and editing scenes

Identify the room or zone and give each light its own settings. The command
below saves both actions in one request. Only the named lights are included.
Brightness, color, and temperature imply the same power state as a live update.
Use an explicit `--off LIGHT` to save a positive brightness for a light that
should remain off. Names and UUIDs both work, and flags can be repeated.

```sh
huego scene create Reading --room "Living room" --on Armchair --temperature Armchair=2700 --brightness Armchair=65 --on Sofa --color Sofa=gold --brightness Sofa=20
huego scene get "Living room/Reading" --json
huego scene update "Living room/Reading" --brightness Armchair=50 --remove-light Sofa
huego scene activate "Living room/Reading" -t 2
huego scene delete "Living room/Reading"
```

With names containing spaces, quote the entire assignment, e.g.
`--brightness "Desk lamp=40"`. `update` uses the same lighting flags and
preserves the other saved actions. A color or temperature change replaces
the light's previous color mode and effect. Use `--effect` to select an effect.

```sh
huego scene create Evening --room Office --capture
huego scene create Sunset --from Office/Evening --palette orange,pink,purple --speed 0.4 --auto-dynamic true
huego scene update Office/Sunset --capture --name Dusk
```

`--capture` starts with all current lights in the group. `--from` starts
with a saved scene in its original group. Light flags can override either
starting point before the scene is written.

`get --json` shows the stored actions, palette and playback settings.
After activation, `light get <light> --json` reports the bridge's current
state. Use `room update <target> --off` or `zone update <target> --off` to switch off
its lights.
Serialize edits to the same scene, since Hue writes its actions as one array.

## Scripts and agents

- `--json` works on every command. Lists are JSON arrays (empty, never null),
  `get` commands single objects, control commands the bridge's response, and
  `events --json` one JSON object per line.
- `list --names` prints one name per line, for `fzf` or `walker --dmenu`.
- Errors go to stderr; with `--json` as
  `{"error": "…", "code": "…", "candidates": […]}`. `candidates` lists the
  IDs to choose from when a name is ambiguous.

| Exit code | `code` | Meaning |
| --------- | ------ | ------- |
| 0 | | success |
| 1 | `error`, `bridge_error` | the bridge rejected the request, or another failure |
| 2 | `usage` | invalid arguments or flags; nothing was sent to the bridge |
| 3 | `not_found`, `ambiguous` | no resource, or more than one, matches the name |
| 4 | `not_configured`, `unauthorized` | run `huego setup`, or the app key was revoked |
| 5 | `unreachable` | the bridge did not answer |

## Library

`internal/hue` is the client the CLI wraps:

```go
client := hue.NewClient(config.Bridge{IP: "192.168.1.10", AppKey: "..."})

lights, err := client.Lights.ListWithRooms(ctx)
id, err := client.Rooms.ResolveTarget(ctx, "Kitchen")
_, err = hue.SetHex(ctx, client.Rooms, id, "#ff8800", nil, nil)
_, err = client.Scenes.Activate(ctx, sceneID, hue.SceneActivation{Dynamic: true})
devices, err := client.Devices.ListDetailed(ctx)

err = client.WatchEvents(ctx, hue.EventWatch{Event: func(e hue.Event) { … }})
body, err := client.Raw(ctx, http.MethodGet, "behavior_instance", nil)
```

`Client.Lights`, `Rooms`, `Zones`, and `Home` all satisfy `hue.Controllable`,
so `hue.TurnOn`, `SetBrightness`, `Brighten`, `SetHex`,
`SetColorTemperature`, `Identify`, and friends work on any of them.

## Development

```sh
go build ./...
go test ./...
./scripts/format.sh          # gofumpt + gci
./scripts/lint.sh            # golangci-lint
./scripts/check-coverage.sh  # go test -cover, threshold defaults to 90
```

## See also

[hueify](https://github.com/mathisarends/hueify), the Python client huego
was ported from, which also covers entertainment-area streaming.
