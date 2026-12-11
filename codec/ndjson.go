package codec

import (
	"bufio"
	"bytes"
	"io"

	"github.com/zakotixera/tix-shared/errx"
)

// NDJSONEncoder writes typed records as newline-delimited unescaped JSON lines (JSONL).
type NDJSONEncoder[T any] struct {
	w io.Writer
}

// NewNDJSONEncoder creates a streaming JSONL writer.
func NewNDJSONEncoder[T any](w io.Writer) *NDJSONEncoder[T] {
	return &NDJSONEncoder[T]{w: w}
}

// Encode appends one compact JSON line terminated by `\n`.
func (e *NDJSONEncoder[T]) Encode(record T) error {
	line, err := MarshalJSONNoEscape(record)
	if err != nil {
		return err
	}
	line = append(line, '\n')
	if _, writeErr := e.w.Write(line); writeErr != nil {
		return errx.Wrap(writeErr, errx.CodeUnavailable, "codec: write NDJSON line")
	}
	return nil
}

// DecodeNDJSON parses all non-empty newline-delimited JSON lines from r into a slice of T.
func DecodeNDJSON[T any](r io.Reader) ([]T, error) {
	scanner := bufio.NewScanner(r)
	// Allow up to 4 MiB per JSON line for rich audit/recording payloads.
	scanner.Buffer(make([]byte, 0, 64*1024), 4<<20)

	var out []T
	for scanner.Scan() {
		trimmed := bytes.TrimSpace(scanner.Bytes())
		if len(trimmed) == 0 {
			continue
		}
		item, err := Decode[T](JSON, trimmed)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	if scanErr := scanner.Err(); scanErr != nil {
		return nil, errx.Wrap(scanErr, errx.CodeInvalidArgument, "codec: read NDJSON stream")
	}
	return out, nil
}
