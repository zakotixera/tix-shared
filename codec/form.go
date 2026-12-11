package codec

import (
	"fmt"
	"net/url"
	"reflect"
	"strconv"
	"strings"

	"github.com/zakotixera/tix-shared/errx"
)

// Form implements Codec for `application/x-www-form-urlencoded` bodies and query parameters.
var Form Codec = formCodec{}

type formCodec struct{}

func (formCodec) Format() Format      { return FormatForm }
func (formCodec) ContentType() string { return "application/x-www-form-urlencoded; charset=utf-8" }

func (formCodec) Marshal(v any) ([]byte, error) {
	return MarshalForm(v)
}

func (formCodec) Unmarshal(data []byte, dst any) error {
	vals, err := url.ParseQuery(string(data))
	if err != nil {
		return errx.Wrap(err, errx.CodeInvalidArgument, "codec: parse form query")
	}
	switch target := dst.(type) {
	case *url.Values:
		*target = vals
		return nil
	case *map[string]string:
		m := make(map[string]string, len(vals))
		for k, list := range vals {
			if len(list) > 0 {
				m[k] = list[0]
			}
		}
		*target = m
		return nil
	default:
		return decodeValuesIntoStruct(vals, dst)
	}
}

// MarshalForm encodes a struct, map[string]string, map[string][]string, or url.Values
// into deterministic key-sorted `application/x-www-form-urlencoded` bytes.
func MarshalForm(v any) ([]byte, error) {
	vals, err := EncodeValues(v)
	if err != nil {
		return nil, err
	}
	return []byte(vals.Encode()), nil
}

// EncodeValues converts a struct (honoring `form`, `query`, `url`, or `json` field tags),
// `map[string]string`, or `url.Values` into a `url.Values` map suitable for HTTP query
// signing (e.g. WBI / timestamp+nonce parameters) or form POST bodies.
func EncodeValues(v any) (url.Values, error) {
	if v == nil {
		return url.Values{}, nil
	}
	switch typed := v.(type) {
	case url.Values:
		out := make(url.Values, len(typed))
		for k, list := range typed {
			cp := make([]string, len(list))
			copy(cp, list)
			out[k] = cp
		}
		return out, nil
	case map[string]string:
		out := make(url.Values, len(typed))
		for k, val := range typed {
			out.Set(k, val)
		}
		return out, nil
	}

	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return url.Values{}, nil
		}
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Struct {
		return nil, errx.Errorf(errx.CodeInvalidArgument, "codec: EncodeValues unsupported kind %s", rv.Kind())
	}

	out := make(url.Values)
	st := rv.Type()
	for i := 0; i < rv.NumField(); i++ {
		fv := rv.Field(i)
		ft := st.Field(i)
		if !ft.IsExported() {
			continue
		}
		key, omitEmpty := extractFormTag(ft)
		if key == "-" {
			continue
		}
		if err := appendReflectValue(out, key, fv, omitEmpty); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func extractFormTag(f reflect.StructField) (key string, omitEmpty bool) {
	for _, tagName := range []string{"form", "query", "url", "json"} {
		raw := f.Tag.Get(tagName)
		if raw == "" {
			continue
		}
		parts := strings.Split(raw, ",")
		name := parts[0]
		if name == "-" {
			return "-", false
		}
		for _, opt := range parts[1:] {
			if opt == "omitempty" {
				omitEmpty = true
			}
		}
		if name != "" {
			return name, omitEmpty
		}
	}
	return f.Name, omitEmpty
}

func appendReflectValue(dst url.Values, key string, fv reflect.Value, omitEmpty bool) error {
	for fv.Kind() == reflect.Pointer {
		if fv.IsNil() {
			return nil
		}
		fv = fv.Elem()
	}
	if omitEmpty && fv.IsZero() {
		return nil
	}

	switch fv.Kind() {
	case reflect.String:
		dst.Add(key, fv.String())
	case reflect.Bool:
		dst.Add(key, strconv.FormatBool(fv.Bool()))
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		dst.Add(key, strconv.FormatInt(fv.Int(), 10))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		dst.Add(key, strconv.FormatUint(fv.Uint(), 10))
	case reflect.Float32, reflect.Float64:
		dst.Add(key, strconv.FormatFloat(fv.Float(), 'f', -1, fv.Type().Bits()))
	case reflect.Slice:
		for i := 0; i < fv.Len(); i++ {
			if err := appendReflectValue(dst, key, fv.Index(i), false); err != nil {
				return err
			}
		}
	default:
		if s, ok := fv.Interface().(fmt.Stringer); ok {
			dst.Add(key, s.String())
			return nil
		}
		return errx.Errorf(errx.CodeInvalidArgument, "codec: unsupported form field %q of kind %s", key, fv.Kind())
	}
	return nil
}

func decodeValuesIntoStruct(vals url.Values, dst any) error {
	rv := reflect.ValueOf(dst)
	if rv.Kind() != reflect.Pointer || rv.IsNil() || rv.Elem().Kind() != reflect.Struct {
		return errx.New(errx.CodeInvalidArgument, "codec: form destination must be a non-nil pointer to struct, map[string]string, or url.Values")
	}
	sv := rv.Elem()
	st := sv.Type()
	for i := 0; i < sv.NumField(); i++ {
		fv := sv.Field(i)
		ft := st.Field(i)
		if !fv.CanSet() {
			continue
		}
		key, _ := extractFormTag(ft)
		if key == "-" {
			continue
		}
		list, ok := vals[key]
		if !ok || len(list) == 0 {
			continue
		}
		if err := assignScalarFromForm(fv, list[0], key); err != nil {
			return err
		}
	}
	return nil
}

func assignScalarFromForm(fv reflect.Value, raw, key string) error {
	switch fv.Kind() {
	case reflect.String:
		fv.SetString(raw)
	case reflect.Bool:
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return errx.Wrap(err, errx.CodeInvalidArgument, "codec: invalid bool form field "+key)
		}
		fv.SetBool(b)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(raw, 10, fv.Type().Bits())
		if err != nil {
			return errx.Wrap(err, errx.CodeInvalidArgument, "codec: invalid int form field "+key)
		}
		fv.SetInt(n)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := strconv.ParseUint(raw, 10, fv.Type().Bits())
		if err != nil {
			return errx.Wrap(err, errx.CodeInvalidArgument, "codec: invalid uint form field "+key)
		}
		fv.SetUint(n)
	default:
		return errx.Errorf(errx.CodeInvalidArgument, "codec: unsupported form target field %q", key)
	}
	return nil
}
