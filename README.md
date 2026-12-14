# BotVane

[![CI](https://github.com/temamagic/BotVane/actions/workflows/test.yml/badge.svg)](https://github.com/temamagic/BotVane/actions/workflows/test.yml) [![License: MIT](https://img.shields.io/badge/license-MIT-14746f)](LICENSE) · [Русская версия](README.ru.md) · [Examples](scenarios/) · [Container](https://github.com/temamagic/BotVane/pkgs/container/botvane)

Test a Telegram bot end to end with YAML scenarios. Run the same files in CI or step through them in a local web editor. BotVane sends updates through [tgfake](https://github.com/EvilFreelancer/tgfake) and checks the Bot API calls your bot actually makes. The demo needs no Telegram account or real bot token.

![BotVane running a coffee order one step at a time, with live inline buttons in the chat](docs/screenshots/steps.png)

## Try it with Docker Compose

```sh
git clone https://github.com/temamagic/BotVane.git
cd BotVane
mkdir -p reports
export BOTVANE_USER="$(id -u):$(id -g)"
docker compose --profile demo --profile gui up -d --build --wait
```

Open [localhost:8080](http://127.0.0.1:8080), select **Кофейня · заказ** and click **Запустить по шагам**. Step through the order with **Выполнить шаг**, then finish with **Выполнить оставшиеся**. The chat shows the messages and buttons at each step. The current web interface is in Russian.

Run the whole suite in the same Compose network, then stop the demo.

```sh
docker compose run --rm --build botvane suite -strict-api /scenarios
docker compose --profile demo --profile gui down
```

The editor saves changes directly to `scenarios/`. Keep the editor and simulator on a trusted local network. Reports contain message bodies and Bot API parameters, so use synthetic data and keep reports out of Git.

## Write a scenario

This short example uses the included demo bot. It sends a command, captures the reply and checks an exact button label.

```yaml
schema_version: 2
name: Coffee menu
description: Check that the menu offers a cappuccino.
chat_id: 5010
steps:
  - {id: order, type: send_message, text: /coffee}
  - {id: menu, type: wait_call, method: sendMessage, save_as: drinks}
  - id: cappuccino
    type: assert
    assertion:
      kind: button_text
      call_ref: drinks
      expected: "☕ Капучино"
```

| Runnable example | What it checks |
| --- | --- |
| [Confirm an order](scenarios/coffee-order.yaml) | Choose a drink, check its size, confirm and verify pickup instructions |
| [Change a drink](scenarios/coffee-change.yaml) | Go back, switch to a latte and verify the edited receipt |
| [Cancel and reopen](scenarios/coffee-cancel.yaml) | Check the cancellation message and a fresh keyboard |
| [Inline menu](scenarios/menu.yaml) | Check typing, callback acknowledgement and the complete API response |
| [Parameterized echo](scenarios/parameter-echo.yaml) | Substitute an order ID and verify the exact reply |

![YAML editor and a completed coffee order](docs/screenshots/editor.png)

## Use your own bot

1. Start a fresh simulator with `docker compose up -d --wait tgfake`. Stop the demo bot first so only your bot consumes its updates.
2. Point your bot's Telegram API base URL at `http://127.0.0.1:18790` and use a fake token such as `123456:BOTVANE_DEMO`. Start your bot in polling mode with test dependencies.
3. Build the runner with Go 1.27.5 and run your own scenarios. Use `TGFAKE_URL` or `-url` for another simulator address.

```sh
mkdir -p reports
go build -o bin/botvane ./cmd/botvane
bin/botvane validate tests/scenarios/start.yaml
bin/botvane describe tests/scenarios/start.yaml
bin/botvane run -strict-api tests/scenarios/start.yaml
bin/botvane suite -strict-api -format json tests/scenarios > reports/suite.json
bin/botvane gui -dir tests/scenarios
```

With `-strict-api`, rejected API calls fail the run even if a later message satisfies the YAML checks. Exit codes are **0** for success, **1** for a failed check or wait timeout and **2** for a configuration or execution error. Use `report FILE` and `compare BASELINE CURRENT` to inspect saved runs offline.

For application state, add an optional [fixture adapter](docs/fixtures.md) to your bot's repository. It can reset test data, inject events and supply per-scenario coverage. BotVane does not require the bot to be written in Go.

## Container and CI

```sh
docker run --rm ghcr.io/temamagic/botvane:latest validate /scenarios/coffee-order.yaml
```

The image includes the CLI, web UI and examples. Run tgfake and your bot separately. For a containerized suite, put the runner on their network, point `TGFAKE_URL` at the simulator service and mount your scenario and report directories at `/scenarios` and `/reports`. The image runs as UID 65532 by default and has no shell. Use `docker run` or Compose from the CI job.

[GitHub Actions](.github/workflows/test.yml) runs Go tests, the race detector, dependency checks, the demo suite, browser tests and a Docker smoke test. After checks pass, pushes to `main` publish `latest` and `sha-<full commit>` for Linux amd64 and arm64. A tag such as `v1.2.3` publishes `1.2.3`. Pin an image digest for reproducible CI runs.

## Development

```sh
go test -race ./...
go test -tags headless ./cmd/botvane
go install github.com/EvilFreelancer/tgfake/cmd/tgfake@v1.4.0
export TGFAKE_BIN="$(go env GOPATH)/bin/tgfake"
bash scripts/e2e.sh
```

The end-to-end script uses Bash, curl and jq. For UI checks run `npm ci --prefix scripts/ui`, install Chromium with `(cd scripts/ui && npx playwright install chromium)` and set `BOTVANE_UI_SMOKE=1`. Set `BOTVANE_SCREENSHOTS=docs/screenshots` as well to regenerate the screenshots on the disposable demo.

[JSON Schema](schema/scenario-v2.schema.json) · [Scenario reference (RU)](docs/scenarios.md) · [CLI and reports (RU)](docs/cli-reports.md) · [Fixture API (RU)](docs/fixtures.md)

## License

[MIT](LICENSE) © 2026 Artem Fedorov ([@temamagic](https://github.com/temamagic)) and BotVane contributors. See [third-party notices](THIRD_PARTY_NOTICES.md) for the libraries, simulator and tools behind BotVane.
