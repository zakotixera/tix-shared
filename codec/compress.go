package codec

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"io"
	"strings"

	"github.com/zakotixera/tix-shared/errx"
)

// CompressGzip compresses raw bytes using standard GZIP framing.
func CompressGzip(raw []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(raw); err != nil {
		_ = zw.Close()
		return nil, errx.Wrap(err, errx.CodeInternal, "codec: gzip write failed")
	}
	if err := zw.Close(); err != nil {
		return nil, errx.Wrap(err, errx.CodeInternal, "codec: gzip close failed")
	}
	return buf.Bytes(), nil
}

// CompressZlib compresses raw bytes using standard ZLIB framing.
func CompressZlib(raw []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	if _, err := zw.Write(raw); err != nil {
		_ = zw.Close()
		return nil, errx.Wrap(err, errx.CodeInternal, "codec: zlib write failed")
	}
	if err := zw.Close(); err != nil {
		return nil, errx.Wrap(err, errx.CodeInternal, "codec: zlib close failed")
	}
	return buf.Bytes(), nil
}

// DecompressHTTPBody transparently decodes HTTP response payloads when custom
// `Accept-Encoding` headers disable Go's automatic Transport gzip handling.
// Supported encodings: "", "identity", "gzip", "x-gzip", "zlib", "deflate".
// Enforces maxBytes decompression limit to guard against zip-bomb memory exhaustion.
func DecompressHTTPBody(contentEncoding string, body []byte, maxBytes int64) ([]byte, error) {
	if len(body) == 0 {
		return body, nil
	}
	if maxBytes <= 0 {
		maxBytes = 8 << 20 // 8 MiB safety ceiling
	}
	enc := strings.ToLower(strings.TrimSpace(contentEncoding))
	switch enc {
	case "", "identity":
		if int64(len(body)) > maxBytes {
			return nil, errx.Errorf(errx.CodePlatformRejected, "codec: body exceeds %d byte safety limit", maxBytes)
		}
		return body, nil

	case "gzip", "x-gzip":
		zr, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			return nil, errx.Wrap(err, errx.CodePlatformRejected, "codec: invalid gzip stream")
		}
		defer zr.Close()
		return readBounded(zr, maxBytes)

	case "zlib":
		zr, err := zlib.NewReader(bytes.NewReader(body))
		if err != nil {
			return nil, errx.Wrap(err, errx.CodePlatformRejected, "codec: invalid zlib stream")
		}
		defer zr.Close()
		return readBounded(zr, maxBytes)

	case "deflate":
		// RFC 9110 "deflate" is zlib-wrapped deflate, though broken servers sometimes emit raw flate.
		if zr, zlibErr := zlib.NewReader(bytes.NewReader(body)); zlibErr == nil {
			out, readErr := readBounded(zr, maxBytes)
			_ = zr.Close()
			if readErr == nil {
				return out, nil
			}
		}
		fr := flate.NewReader(bytes.NewReader(body))
		defer fr.Close()
		return readBounded(fr, maxBytes)

	default:
		return nil, errx.Errorf(errx.CodeUnsupported, "codec: unsupported Content-Encoding %q", contentEncoding)
	}
}

func readBounded(r io.Reader, maxBytes int64) ([]byte, error) {
	out, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, errx.Wrap(err, errx.CodePlatformRejected, "codec: decompression stream error")
	}
	if int64(len(out)) > maxBytes {
		return nil, errx.Errorf(errx.CodePlatformRejected, "codec: decompressed payload exceeded %d byte limit", maxBytes)
	}
	return out, nil
}
