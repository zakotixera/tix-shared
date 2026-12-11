// Package codec provides wire encoding/decoding, URL-safe unescaped JSON,
// deterministic canonical JSON, struct-to-form/query serialization, bounded
// gzip/zlib/deflate payload compression, streaming NDJSON, and anti-corruption
// wire translation (polymorphic JSON types, upstream envelope/error codebooks,
// risk-header interception, HTTP Date clock extraction, and schema drift tracking).
package codec

import (
	"bytes"
	"encoding/json"
	"io"

	"github.com/zakotixera/tix-shared/errx"
)

// Format identifies a wire serialization format.
type Format string

const (
	FormatJSON          Format = "json"
	FormatCanonicalJSON Format = "json+canonical"
	FormatForm          Format = "form"
	FormatNDJSON        Format = "ndjson"
)

// Codec defines a pluggable wire serializer and deserializer.
type Codec interface {
	Format() Format
	ContentType() string
	Marshal(v any) ([]byte, error)
	Unmarshal(data []byte, dst any) error
}

// JSONCodec implements Codec for JSON payloads with configurable HTML escaping
// and strict unknown-field rejection.
type JSONCodec struct {
	EscapeHTML            bool
	DisallowUnknownFields bool
	Indent                string
}

var (
	// JSON is the default URL-safe JSON codec (EscapeHTML=false so `&`, `<`, `>` in
	// cashier URLs, signatures, and QR payloads are never mangled into `\u0026`).
	JSON Codec = JSONCodec{EscapeHTML: false}

	// StrictJSON rejects unknown JSON object keys on decode, suited for control-plane
	// configuration and strict internal RPC contracts.
	StrictJSON Codec = JSONCodec{EscapeHTML: false, DisallowUnknownFields: true}
)

func (c JSONCodec) Format() Format      { return FormatJSON }
func (c JSONCodec) ContentType() string { return "application/json; charset=utf-8" }

// Marshal encodes v as JSON without trailing newline.
func (c JSONCodec) Marshal(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(c.EscapeHTML)
	if c.Indent != "" {
		enc.SetIndent("", c.Indent)
	}
	if err := enc.Encode(v); err != nil {
		return nil, errx.Wrap(err, errx.CodeInvalidArgument, "codec: marshal JSON")
	}
	out := buf.Bytes()
	if len(out) > 0 && out[len(out)-1] == '\n' {
		out = out[:len(out)-1]
	}
	return bytes.Clone(out), nil
}

// Unmarshal decodes JSON bytes into dst pointer.
func (c JSONCodec) Unmarshal(data []byte, dst any) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return errx.New(errx.CodeInvalidArgument, "codec: empty JSON input")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	if c.DisallowUnknownFields {
		dec.DisallowUnknownFields()
	}
	if err := dec.Decode(dst); err != nil {
		return errx.Wrap(err, errx.CodeInvalidArgument, "codec: unmarshal JSON")
	}
	// Ensure no trailing garbage tokens follow the top-level JSON value.
	var extra any
	if tailErr := dec.Decode(&extra); tailErr != io.EOF {
		return errx.New(errx.CodeInvalidArgument, "codec: unexpected trailing data after JSON value")
	}
	return nil
}

// MarshalJSONNoEscape encodes v into compact JSON with HTML escaping disabled.
func MarshalJSONNoEscape(v any) ([]byte, error) {
	return JSON.Marshal(v)
}

// UnmarshalStrict decodes JSON data into T while rejecting unknown object fields.
func UnmarshalStrict[T any](data []byte) (T, error) {
	return Decode[T](StrictJSON, data)
}

// Encode serializes typed value v using c (defaults to JSON if nil).
func Encode[T any](c Codec, v T) ([]byte, error) {
	if c == nil {
		c = JSON
	}
	return c.Marshal(v)
}

// Decode deserializes data into typed value T using c (defaults to JSON if nil).
func Decode[T any](c Codec, data []byte) (T, error) {
	var out T
	if c == nil {
		c = JSON
	}
	if err := c.Unmarshal(data, &out); err != nil {
		return out, err
	}
	return out, nil
}
