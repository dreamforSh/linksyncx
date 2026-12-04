package apicompat

import (
	"bytes"
	"encoding/json"
	"errors"
)

// errNotJSONString is what unmarshalJSONString reports for a value that can
// be neither a JSON string nor null. Callers only test the error for nil.
var errNotJSONString = errors.New("apicompat: JSON value is not a string")

// unmarshalJSONString is json.Unmarshal(raw, s) for a string target, except
// that a value which cannot decode into a string fails without being read.
//
// The bridges probe content with "try a string, then an array of parts". A
// failed string decode is not cheap: encoding/json consumes the whole
// rejected value before reporting the type mismatch, so every array content
// (tool results, part lists, replayed histories) was scanned twice. Only a
// JSON string or null decode into a string without error; anything else
// whose first token is visibly another kind fails here at once. Whether s is
// written and whether the error is nil match json.Unmarshal exactly.
func unmarshalJSONString(raw []byte, s *string) error {
	for _, c := range raw {
		switch c {
		case ' ', '\t', '\n', '\r':
			continue
		case '"', 'n':
			return json.Unmarshal(raw, s)
		}
		return errNotJSONString
	}
	return json.Unmarshal(raw, s)
}

// bytesTrimSpace trims leading and trailing white space (unicode.IsSpace, as
// strings.TrimSpace does) without copying: the result aliases raw. Its
// capacity is clipped to its length, so appending to it can never overwrite
// the bytes of raw that follow.
func bytesTrimSpace(raw json.RawMessage) json.RawMessage {
	trimmed := bytes.TrimSpace(raw)
	if trimmed == nil {
		// strings.TrimSpace of an empty or all-space input converted back to
		// a RawMessage is a non-nil empty slice.
		return json.RawMessage{}
	}
	return json.RawMessage(trimmed[:len(trimmed):len(trimmed)])
}
