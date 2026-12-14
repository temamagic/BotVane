# scenario-testing Specification

## Purpose

Воспроизводимые сценарии проверяют взаимодействие независимого процесса бота с эмулятором Telegram Bot API.

## Requirements

### Requirement: Transport-driven interaction
BotVane SHALL inject text and inline keyboard taps using tgfake simulation endpoints and observe new matching Bot API calls with bounded waits.

#### Scenario: Confirm an inline action
- **WHEN** a scenario sends a message and taps the returned inline button
- **THEN** it can observe typing, the menu and the answer for this callback

#### Scenario: Repeat against an existing journal
- **WHEN** matching calls exist before the test action
- **THEN** those calls cannot satisfy the wait for its result

### Requirement: Deterministic assertions
BotVane SHALL validate its versioned YAML before running and compare recorded payloads by full JSON equality, partial match and text assertions.

#### Scenario: Unexpected response
- **WHEN** the selected response differs from the expected JSON
- **THEN** the report identifies the failing step and the mismatch

#### Scenario: Telegram emulator did not send a response
- **WHEN** a recorded call explicitly indicates that its HTTP response was not sent
- **THEN** request checks can still inspect its parameters and response checks record an unavailable observation

### Requirement: Shared CLI and GUI runner
BotVane SHALL run scenarios through the same engine from a command line and a local unauthenticated YAML editor.

#### Scenario: CI execution
- **WHEN** a CI job runs a valid scenario
- **THEN** it receives a machine-readable report on request and a nonzero exit code for failure

#### Scenario: Local editing
- **WHEN** a user opens, edits, saves and runs a YAML file
- **THEN** the editor shows the result of each executed step

### Requirement: Visual scenario authoring
BotVane SHALL offer form and YAML views of the same draft for all supported action and assertion types.

#### Scenario: Round trip between views
- **WHEN** a user edits an action in the form, changes its YAML, and returns to the form
- **THEN** both views show the latest values and Save and Run operate on this draft

#### Scenario: Malformed YAML
- **WHEN** a YAML draft cannot be represented by the visual editor
- **THEN** the user can see the error and correct the original draft in code view

#### Scenario: Concurrent edits of one file
- **WHEN** one editor tab saves a new revision after a second tab opened the previous revision
- **THEN** a save from the second tab reports a conflict and retains its draft for recovery

### Requirement: Interactive test chat
BotVane SHALL show the selected tgfake chat transcript during scenario execution and support manual text messages and inline callback taps.

#### Scenario: Manual interaction
- **WHEN** the user sends a command and presses a callback button
- **THEN** the chat displays the simulated user message, the bot's replies, callback acknowledgment and edits reported by tgfake

#### Scenario: Scenario run
- **WHEN** the user runs the scenario from the GUI
- **THEN** the chat shows its configured conversation and manual sends are suspended while it executes

### Requirement: Parameterized scenario contract
BotVane SHALL validate its published versioned scenario schema and resolve named string parameters before transport I/O.

#### Scenario: Reuse an input in an expectation
- **WHEN** a caller supplies a value for a template used in a message and an assertion
- **THEN** both steps use the same literal value and an unresolved input fails preflight

### Requirement: Human-readable scenario and evidence
BotVane SHALL describe scenario steps in order, include optional author descriptions, and render observed assertion evidence from the saved run.

#### Scenario: Inspect an offline failure
- **WHEN** a user opens a failed report after the stand is stopped
- **THEN** the CLI prints the operation, step ID, author context, expected and actual values

#### Scenario: Preview a draft
- **WHEN** a user selects the GUI step overview or uses the CLI describe command
- **THEN** they receive the same resolved plan without sending a bot message

### Requirement: Historical workflow reports
BotVane SHALL save independent reports and compare a baseline and candidate offline by step identity.

#### Scenario: Regression in a repeated run
- **WHEN** a previously passing check fails with new observations
- **THEN** comparison identifies the check and the command signals a regression to CI

#### Scenario: Headless environment
- **WHEN** only the headless build is installed
- **THEN** validation, description, execution and report processing require no GUI package or assets

#### Scenario: Sequential suite with shared parameters
- **WHEN** a caller supplies files or a directory and an override used by one scenario
- **THEN** the CLI resolves it for the relevant scenarios, runs cases in deterministic order, returns an aggregate exit status and includes each artifact path in the JSON summary

#### Scenario: Preserve independent executions
- **WHEN** the same valid scenario is run repeatedly from the GUI or CLI
- **THEN** each started run records timestamps, a plan and executed evidence in a distinct complete artifact unless persistence is explicitly disabled

#### Scenario: Structural validation for editors
- **WHEN** an editor loads the published JSON Schema or an agent exports it with the schema command
- **THEN** both receive the same draft 2020-12 contract, with execution-order checks and parameter resolution provided by the offline validate command

### Requirement: Scenario run history in the editor
The GUI SHALL list saved CLI and GUI reports by scenario name and compare a user-selected baseline and current run with the offline comparison rules.

#### Scenario: Inspect two earlier runs
- **WHEN** a user opens the history of a scenario, selects two distinct saved runs and requests a comparison
- **THEN** the GUI identifies regressing steps by ID and expands their recorded evidence, including available expected and observed values

#### Scenario: Inspect a single earlier run
- **WHEN** a user opens an individual report from the history
- **THEN** the GUI displays its saved steps without executing the scenario

### Requirement: YAML keyboard indentation
The code editor SHALL support two-space indentation at the cursor and indentation changes on selected lines.

#### Scenario: Indent a block of YAML
- **WHEN** a user selects multiple lines and presses Tab followed by Shift+Tab
- **THEN** the lines gain and then lose one indentation level while keyboard focus stays in the editor
