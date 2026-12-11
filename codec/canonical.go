package codec

import (
	"bytes"
	"encoding/json"
	"slices"

	"github.com/zakotixera/tix-shared/errx"
)

// CanonicalJSON is a deterministic JSON Codec that recursively sorts object keys,
// strips insignificant whitespace, preserves exact number tokens via json.Number,
// and disables HTML escaping. Ideal for request signatures, idempotency digests,
// and reproducible golden snapshots.
var CanonicalJSON Codec = canonicalJSONCodec{}

type canonicalJSONCodec struct{}

func (canonicalJSONCodec) Format() Format      { return FormatCanonicalJSON }
func (canonicalJSONCodec) ContentType() string { return "application/json; charset=utf-8" }

func (canonicalJSONCodec) Marshal(v any) ([]byte, error) {
	return MarshalCanonicalJSON(v)
}

func (canonicalJSONCodec) Unmarshal(data []byte, dst any) error {
	return JSON.Unmarshal(data, dst)
}

// MarshalCanonicalJSON serializes v into deterministic, key-sorted, unescaped JSON bytes.
func MarshalCanonicalJSON(v any) ([]byte, error) {
	initial, err := MarshalJSONNoEscape(v)
	if err != nil {
		return nil, err
	}
	return CanonicalizeJSONBytes(initial)
}

// CanonicalizeJSONBytes normalizes raw JSON bytes into deterministic key-sorted compact form.
func CanonicalizeJSONBytes(raw []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()

	var tree any
	if err := dec.Decode(&tree); err != nil {
		return nil, errx.Wrap(err, errx.CodeInvalidArgument, "codec: parse JSON for canonicalization")
	}

	var out bytes.Buffer
	if err := writeCanonicalValue(&out, tree); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func writeCanonicalValue(buf *bytes.Buffer, v any) error {
	switch val := v.(type) {
	case nil:
		buf.WriteString("null")
	case bool:
		if val {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case json.Number:
		buf.WriteString(val.String())
	case string:
		encoded, err := MarshalJSONNoEscape(val)
		if err != nil {
			return err
		}
		buf.Write(encoded)
	case []any:
		buf.WriteByte('[')
		for i, item := range val {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeCanonicalValue(buf, item); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	case map[string]any:
		keys := make([]string, 0, len(val))
		for k := range val {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		buf.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			keyBytes, err := MarshalJSONNoEscape(k)
			if err != nil {
				return err
			}
			buf.Write(keyBytes)
			buf.WriteByte(':')
			if err := writeCanonicalValue(buf, val[k]); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	default:
		encoded, err := MarshalJSONNoEscape(val)
		if err != nil {
			return err
		}
		buf.Write(encoded)
	}
	return nil
}
