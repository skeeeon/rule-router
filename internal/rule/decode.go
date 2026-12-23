package rule

import (
	"bytes"
	stdjson "encoding/json"
	"errors"

	json "github.com/goccy/go-json"
)

var errTrailingText = errors.New("not JSON: text follows the first value")

// decodeJSON decodes a message payload or KV value. Numbers stay json.Number,
// so large integers keep their precision.
//
// The decoder stops after one value, so plain text that merely starts like a
// scalar would lose the rest: "10.0.0.1" read as 10.0, "0012" as 0. A scalar
// therefore has to be the whole input. Objects and arrays stay lenient, because
// some devices send a trailing NUL or a second document after them.
func decodeJSON(raw []byte) (any, error) {
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	switch v.(type) {
	case map[string]any, []any:
		return v, nil
	}
	if !stdjson.Valid(raw) {
		return nil, errTrailingText
	}
	return v, nil
}

// DecodeKVValue turns a stored KV value into what rules see: decoded JSON, or
// the text itself when it is not JSON. The cache and direct reads both use it,
// so turning the cache off cannot change a rule's result.
func DecodeKVValue(raw []byte) any {
	if len(raw) == 0 {
		return nil
	}
	v, err := decodeJSON(raw)
	if err != nil {
		return string(raw)
	}
	return v
}
