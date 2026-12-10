// Package codexconfig validates settings against the configuration schema of
// the Codex version shipped in the Workspace image.
package codexconfig

import (
	"embed"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"

	"github.com/coachpo/cloudex/apps/api/internal/codexupstream"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
)

// schema/<version>.json is codex-rs/core/config.schema.json from the matching
// rust-v<version> release of https://github.com/openai/codex.
//
//go:embed schema/*.json
var schemas embed.FS

var loadSchema = sync.OnceValues(func() (*jsonschema.Schema, error) {
	filename := "schema/" + codexupstream.CodexClientVersion + ".json"
	f, err := schemas.Open(filename)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	schema, err := jsonschema.UnmarshalJSON(f)
	if err != nil {
		return nil, err
	}
	compiler := jsonschema.NewCompiler()
	// JSON Schema treats 1.0 as an integer, while Codex deserializes TOML
	// integers and floats separately and checks Rust's fixed-width ranges.
	for name, bounds := range map[string][2]int64{
		"int32":  {math.MinInt32, math.MaxInt32},
		"int64":  {math.MinInt64, math.MaxInt64},
		"uint":   {0, math.MaxInt64},
		"uint8":  {0, math.MaxUint8},
		"uint16": {0, math.MaxUint16},
		"uint32": {0, math.MaxUint32},
		"uint64": {0, math.MaxInt64},
	} {
		compiler.RegisterFormat(&jsonschema.Format{Name: name, Validate: func(value any) error {
			integer, ok := value.(int64)
			if !ok || integer < bounds[0] || integer > bounds[1] {
				return errors.New("expected a TOML integer in range")
			}
			return nil
		}})
	}
	compiler.RegisterFormat(&jsonschema.Format{Name: "double", Validate: func(value any) error {
		if number, ok := value.(float64); ok && (math.IsInf(number, 0) || math.IsNaN(number)) {
			return errors.New("expected a finite number")
		}
		return nil
	}})
	if err := compiler.AddResource(filename, schema); err != nil {
		return nil, err
	}
	return compiler.Compile(filename)
})

// InvalidField identifies the invalid key without exposing a submitted value.
type InvalidField string

func (field InvalidField) Error() string {
	return fmt.Sprintf("config.toml has an invalid or unsupported setting at %q.", string(field))
}

// Validate checks the parsed TOML against the pinned client schema.
func Validate(config map[string]any) error {
	schema, err := loadSchema()
	if err != nil {
		return err
	}
	if err := schema.Validate(config); err != nil {
		// The validator error embeds configuration values and must stay here.
		return InvalidField(fieldPath(err.(*jsonschema.ValidationError)))
	}
	return nil
}

func fieldPath(issue *jsonschema.ValidationError) string {
	path := issue.InstanceLocation
	switch reason := issue.ErrorKind.(type) {
	case *kind.Schema, *kind.Group, *kind.Reference, *kind.AllOf:
		var first string
		for _, cause := range issue.Causes {
			field := fieldPath(cause)
			if first == "" || field < first {
				first = field
			}
		}
		return first
	case *kind.AdditionalProperties:
		path = append(path, slices.Min(reason.Properties))
	case *kind.Required:
		path = append(path, slices.Min(reason.Missing))
	}
	return strings.Join(path, ".")
}
