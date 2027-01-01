# mantela-cli

Generate `mantela.json` and Asterisk configuration from your station's configuration files.

You keep extensions and peer stations as TOML files in one station directory. mantela-cli generates the public `mantela.json` (Mantela 0.1.x) and pjsip / dialplan fragments for Asterisk (20 and 22 LTS) from it.

## Status

Early development. `check`, `build` and `secret check` are implemented, covering stages 0 and 1 (段階0、段階1) of [DESIGN.md](DESIGN.md):

- Extensions: `kind = "device"` only
- Trunks: `[trunk] mode = "register"` only
- No inter-PBX hop: `[asterisk] hop` is ignored
- No commands to edit the station directory or the secrets file: write them by hand

[samples/](samples/) shows the full design (up to stage 2), so it cannot be built yet. [testdata/sample/station](testdata/sample/station) is the subset of it that can.

## Build

Requires Go 1.24 or later.

```sh
go build
```

## Usage

```sh
mantela-cli -C path/to/station check
mantela-cli -C path/to/station build --mantela mantela.json --asterisk out/asterisk
```

`check` reports errors and warnings without writing anything. `build` runs the same checks first.

- `-C DIR`: the station directory (default: the current directory)
- `--mantela FILE`: write `mantela.json`
- `--asterisk DIR`: write `pjsip.conf`, `extensions.conf` and `secrets.required`
- `--check`: write nothing, list the files that are out of date, and exit with 1 if there are any (for CI)

At least one of `--mantela` and `--asterisk` is required. Output paths are relative to the current directory, not to `-C`.

Use a directory dedicated to mantela-cli for `--asterisk`. Generated files start with a header carrying the sha256 of their content, and `build` refuses to overwrite a file without the header or one edited by hand. If any check fails, nothing is written.

`defaults.toml` in the station directory holds default values: `[extension]` has the same structure as `extensions/*.toml`, and `[provider]` the same as `providers/*.toml`. Values in each file take precedence. `[provider.trunk]` applies only to providers that have `[trunk]`. An empty array removes a default: `allow = []`.

### On the PBX

Put the generated files on the PBX (for example in `/etc/asterisk/mantela-cli/`) and include them from your own configuration:

```ini
; /etc/asterisk/pjsip.conf
#include mantela-cli/pjsip.conf

; /etc/asterisk/extensions.conf
#include mantela-cli/extensions.conf
```

mantela-cli does not write passwords: they appear in neither the station directory nor the generated files, so both are safe to commit. Write them by hand in the secrets file (`[asterisk] secrets`, default `/etc/asterisk/pjsip_secrets.conf`) on the PBX. The generated `pjsip.conf` includes that file and inherits from templates in it: `secret-<extension>` for extensions and `secret-trunk-<slug>` for trunks.

```ini
[secret-6001](!)
password = xxxxx
```

If the secrets file is missing, Asterisk loads nothing from `pjsip.conf`. If one template is missing, Asterisk stops reading there, and every extension and trunk after it disappears with only a warning in the log. Check before reloading:

```sh
mantela-cli secret check /etc/asterisk/mantela-cli/secrets.required && asterisk -rx "pjsip reload" && asterisk -rx "dialplan reload"
```

This works without the station directory. It reads the secrets file that the generated `pjsip.conf` next to `secrets.required` includes (`--secrets FILE` to use another), and warns if the generated files were edited by hand. Without an argument, it checks against the station directory instead.

## Development

```sh
go test ./...
go test -run TestGolden . -update   # rewrite the expected files in testdata/*/want
go test -tags=integration ./...     # also load the output into Asterisk 20 and 22 (needs Docker)
```

The first integration run builds Asterisk from source, which takes several minutes. The images are kept and built again only when a file in [test/asterisk](test/asterisk) changes.

## Reference

- https://github.com/tkytel/mantela

## License

[MIT](LICENSE)
