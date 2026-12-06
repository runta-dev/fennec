# Settings

A user changes Fennec's appearance, language, automatic updates, the Fennec Desktop window switch, SSH no-delay, the Magpie integration and telemetry. Each change is saved and survives a restart. `fen settings` prints the whole settings object after every change.

## Sub-features

- `st-read` prints the current settings.
- `st-theme` sets `system`, `light` or `dark`, and refuses other values.
- `st-language` sets `system`, `zh-CN`, `zh-TW`, `en-US`, `en-GB`, `ja` or `ko`, and refuses other values.
- `st-auto-update` turns automatic updates on or off.
- `st-desktop` turns the Fennec Desktop window switch on or off.
- `st-persist` keeps every change across a daemon restart.
- `st-telemetry` shows and changes the telemetry choice.

## How to get to it (user POV)

- Run `fen settings` and `fen settings theme|language <value>`.
- Run `fen settings magpie|auto-update|ssh-nodelay|fennec-desktop on|off` and `fen settings env <production|integration|url>`.
- Run `fen telemetry [status|on|off]`.
- Use the menu bar's Settings or the Desktop window's settings. These entry points are macOS only.

## Driving it with fenbox

Preconditions:

- Run `set` is fresh and `$S doctor set` is all PASS.

- **ST1 Read the defaults.** Run `$S fen set --step ST1 -- settings`. Exit 0, and stdout has `"theme":"system"`, `"language":"system"`, `"no_auto_update":false` and `"fennec_desktop":false`.
- **ST2 Theme.** Run `$S fen set --step ST2 -- settings theme dark`. Exit 0, and stdout has `"theme":"dark"` and `"theme_set":true`.
- **ST3 Unknown theme.** Run `$S fen set --step ST3 -- settings theme bogus`. Exit 1, and stderr is `Unsupported theme or language`. Then run `$S fen set --step ST3 -- settings`. It still has `"theme":"dark"`.
- **ST4 Language.** Run `$S fen set --step ST4 -- settings language ja`. Exit 0, and stdout has `"language":"ja"`. Then run `$S fen set --step ST4 -- settings language fr`. Exit 1, and stderr is `Unsupported theme or language`.
- **ST5 Automatic updates.** Run `$S fen set --step ST5 -- settings auto-update off`. Exit 0, and stdout has `"no_auto_update":true`.
- **ST6 Fennec Desktop switch.** Run `$S fen set --step ST6 -- settings fennec-desktop on`. Exit 0, and stdout has `"fennec_desktop":true`.
- **ST7 Stored on disk.** Run `$S snapshot set st-after`. The file `state/st-after/.config/fennec/settings.json` has `"theme":"dark"`, `"language":"ja"`, `"no_auto_update":true` and `"fennec_desktop":true`.
- **ST8 Survives a restart.** Run `$S fen set --step ST8 -- daemon stop`, `$S fen set --step ST8 -- daemon start` and `$S fen set --step ST8 -- settings`. The values from ST7 are unchanged.
- **ST9 Telemetry.** Run `$S fen set --step ST9 -- telemetry status`. Exit 0, and stdout has `"telemetry":false` and `"off_by_environment":true`.

## Gotchas

- `fen settings magpie on` exits 0 and leaves `"magpie":false` when Magpie is not installed locally. Read the value back.
- `FENNEC_RUNTA_ENV=integration` pins the environment in a run. `fen settings env production` exits 0 and `"environment"` stays `"integration"`.
- `FENNEC_TELEMETRY=off` pins telemetry off in a run. `fen telemetry on` exits 0 and changes nothing. Verify telemetry on only outside fenbox, on a test machine.
- The French, Spanish and other localized READMEs exist, but the app language list is the seven values in `st-language`.
