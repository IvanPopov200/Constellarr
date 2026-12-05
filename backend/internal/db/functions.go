package db

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"strings"

	"modernc.org/sqlite"
)

func init() {
	sqlite.MustRegisterDeterministicScalarFunction("unicode_lower", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		text, ok := args[0].(string)
		if !ok {
			return nil, errors.New("unicode_lower expects text")
		}
		return strings.ToLower(text), nil
	})
	sqlite.MustRegisterDeterministicScalarFunction("json_overlay", 2, overlay)
}

// Catalog edits replace entire top-level fields, including explicit nulls and nested objects.
func overlay(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
	var fields map[string]json.RawMessage
	for _, arg := range args {
		text, ok := arg.(string)
		if !ok || json.Unmarshal([]byte(text), &fields) != nil || fields == nil {
			return nil, errors.New("json_overlay expects two JSON objects")
		}
	}
	body, err := json.Marshal(fields)
	return string(body), err
}
