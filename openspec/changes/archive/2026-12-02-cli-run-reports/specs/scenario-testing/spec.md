## ADDED Requirements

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
