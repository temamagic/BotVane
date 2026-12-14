# Spec Delta

## Purpose

Воспроизводимые сценарии проверяют взаимодействие независимого процесса бота с эмулятором Telegram Bot API.

## ADDED Requirements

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

### Requirement: Shared CLI and GUI runner
BotVane SHALL run scenarios through the same engine from a command line and a local unauthenticated YAML editor.

#### Scenario: CI execution
- **WHEN** a CI job runs a valid scenario
- **THEN** it receives a machine-readable report on request and a nonzero exit code for failure

#### Scenario: Local editing
- **WHEN** a user opens, edits, saves and runs a YAML file
- **THEN** the editor shows the result of each executed step
