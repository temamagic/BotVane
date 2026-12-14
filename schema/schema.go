// Package schema exposes and validates the published BotVane scenario format.
package schema

import (
	"bytes"
	_ "embed"
	"fmt"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// JSON is the version 2 scenario JSON Schema.
//
//go:embed scenario-v2.schema.json
var JSON []byte

var load = sync.OnceValues(func() (*jsonschema.Schema, error) {
	const resource = "scenario-v2.schema.json"
	document, err := jsonschema.UnmarshalJSON(bytes.NewReader(JSON))
	if err != nil {
		return nil, err
	}
	compiler := jsonschema.NewCompiler()
	if err := compiler.AddResource(resource, document); err != nil {
		return nil, err
	}
	return compiler.Compile(resource)
})

// Validate checks a JSON-compatible scenario document against the published schema.
func Validate(document any) error {
	contract, err := load()
	if err != nil {
		return fmt.Errorf("JSON Schema сценария: %w", err)
	}
	return contract.Validate(document)
}
