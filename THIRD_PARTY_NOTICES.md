# Third-party notices

BotVane is released under the [MIT license](LICENSE). The following components retain their own licenses and copyright notices. Copies are included in [licenses](licenses/) and in the published image under `/usr/share/doc/botvane`.

| Component | Purpose | License |
| --- | --- | --- |
| [Go](https://go.dev/) | Runtime and standard library | [BSD-3-Clause](licenses/go.LICENSE) |
| [gotgbot v2](https://github.com/PaulSonOfLars/gotgbot) by Paul Larsen | Demo bot | [MIT](licenses/gotgbot.LICENSE) |
| [jsonschema v6](https://github.com/santhosh-tekuri/jsonschema) by Santhosh Tekuri | Scenario validation | [Apache-2.0](licenses/jsonschema.LICENSE) |
| [go-yaml v3](https://github.com/yaml/go-yaml) | YAML decoding | [MIT and Apache-2.0](licenses/go-yaml.LICENSE) · [NOTICE](licenses/go-yaml.NOTICE) |
| [golang.org/x/text](https://pkg.go.dev/golang.org/x/text) | Text processing | [BSD-3-Clause](licenses/x-text.LICENSE) |
| [yaml 2.9.1](https://github.com/eemeli/yaml) by Eemeli Aro | Browser YAML editor, bundled with Rolldown | [ISC](licenses/yaml-js.LICENSE) |

See [go.mod](go.mod) for pinned Go versions. The web bundle is in [internal/web/static/vendor](internal/web/static/vendor/).

## External tools

- [tgfake](https://github.com/EvilFreelancer/tgfake) by Pavel Rykov provides the Telegram Bot API simulator. The demo runs it as a separate service. [MIT license](https://github.com/EvilFreelancer/tgfake/blob/v1.4.0/LICENSE).
- [Playwright](https://github.com/microsoft/playwright) drives browser tests and screenshots. [Apache-2.0 license](https://github.com/microsoft/playwright/blob/main/LICENSE).
