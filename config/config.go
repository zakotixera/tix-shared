// Package config provides typed JSON + environment-variable configuration
// loading, validation, human-readable Duration marshaling, and lock-free atomic
// hot-reload stores for tix nodes, services, and MyGo clients.
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/zakotixera/tix-shared/errx"
)

// Validator may be implemented by configuration structs to enforce invariants
// automatically during Load and Store.Update.
type Validator interface {
	Validate() error
}

// Duration wraps time.Duration to support both Go duration strings ("250ms", "5s")
// and integer nanosecond numbers in JSON files and MyGo IPC payloads.
type Duration time.Duration

func (d Duration) Std() time.Duration { return time.Duration(d) }
func (d Duration) String() string     { return time.Duration(d).String() }

func (d Duration) MarshalJSON() ([]byte, error) {
	return json.Marshal(time.Duration(d).String())
}

func (d *Duration) UnmarshalJSON(data []byte) error {
	if len(data) == 0 || string(data) == "null" {
		*d = 0
		return nil
	}
	if data[0] == '"' {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		if s == "" {
			*d = 0
			return nil
		}
		parsed, err := time.ParseDuration(s)
		if err != nil {
			return err
		}
		*d = Duration(parsed)
		return nil
	}
	var ns int64
	if err := json.Unmarshal(data, &ns); err != nil {
		return err
	}
	*d = Duration(ns)
	return nil
}

// Load reads optional JSON file at path (if path != "" and exists) onto defaults,
// applies environment overrides under envPrefix (e.g. "TIX"), and runs Validate().
func Load[T any](path string, defaults T, envPrefix string) (T, error) {
	cfg := defaults
	if path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			if !os.IsNotExist(err) {
				return cfg, errx.Wrap(err, errx.CodeInvalidArgument, "failed to read config file")
			}
		} else if strings.TrimSpace(string(raw)) != "" {
			if err := json.Unmarshal(raw, &cfg); err != nil {
				return cfg, errx.Wrap(err, errx.CodeInvalidArgument, "invalid config JSON")
			}
		}
	}
	if envPrefix != "" {
		if err := ApplyEnv(&cfg, envPrefix); err != nil {
			return cfg, err
		}
	}
	if err := validateAny(cfg); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// ApplyEnv populates exported struct fields on target pointer using environment
// variables derived from prefix and field `env` (or `json`) tags.
// Example: prefix="TIX", nested struct `HTTP` with field `Timeout` -> `TIX_HTTP_TIMEOUT`.
func ApplyEnv(target any, prefix string) error {
	rv := reflect.ValueOf(target)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return errx.New(errx.CodeInvalidArgument, "config: target must be a non-nil pointer to struct")
	}
	elem := rv.Elem()
	if elem.Kind() != reflect.Struct {
		return errx.New(errx.CodeInvalidArgument, "config: target must point to a struct")
	}
	cleanPrefix := strings.TrimSuffix(strings.ToUpper(strings.TrimSpace(prefix)), "_")
	return applyStructEnv(elem, cleanPrefix)
}

var (
	stdDurationType = reflect.TypeOf(time.Duration(0))
	cfgDurationType = reflect.TypeOf(Duration(0))
)

func applyStructEnv(sv reflect.Value, prefix string) error {
	st := sv.Type()
	for i := 0; i < sv.NumField(); i++ {
		fv := sv.Field(i)
		ft := st.Field(i)
		if !fv.CanSet() {
			continue
		}
		seg := fieldEnvSegment(ft)
		if seg == "-" {
			continue
		}
		envKey := seg
		if prefix != "" {
			envKey = prefix + "_" + seg
		}

		if fv.Kind() == reflect.Struct && fv.Type() != stdDurationType && fv.Type() != cfgDurationType {
			if err := applyStructEnv(fv, envKey); err != nil {
				return err
			}
			continue
		}

		raw, ok := os.LookupEnv(envKey)
		if !ok {
			continue
		}
		if err := setFieldFromString(fv, raw, envKey); err != nil {
			return err
		}
	}
	return nil
}

func fieldEnvSegment(f reflect.StructField) string {
	if tag := f.Tag.Get("env"); tag != "" {
		return strings.ToUpper(tag)
	}
	if jtag := f.Tag.Get("json"); jtag != "" {
		name := strings.Split(jtag, ",")[0]
		if name == "-" {
			return "-"
		}
		if name != "" {
			return strings.ToUpper(strings.ReplaceAll(name, "-", "_"))
		}
	}
	return strings.ToUpper(f.Name)
}

func setFieldFromString(fv reflect.Value, raw, envKey string) error {
	if fv.Type() == stdDurationType {
		d, err := time.ParseDuration(raw)
		if err != nil {
			return errx.Wrap(err, errx.CodeInvalidArgument, fmt.Sprintf("invalid duration in %s", envKey))
		}
		fv.SetInt(int64(d))
		return nil
	}
	if fv.Type() == cfgDurationType {
		d, err := time.ParseDuration(raw)
		if err != nil {
			return errx.Wrap(err, errx.CodeInvalidArgument, fmt.Sprintf("invalid duration in %s", envKey))
		}
		fv.SetInt(int64(d))
		return nil
	}

	switch fv.Kind() {
	case reflect.String:
		fv.SetString(raw)
	case reflect.Bool:
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return errx.Wrap(err, errx.CodeInvalidArgument, fmt.Sprintf("invalid bool in %s", envKey))
		}
		fv.SetBool(b)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(raw, 10, fv.Type().Bits())
		if err != nil {
			return errx.Wrap(err, errx.CodeInvalidArgument, fmt.Sprintf("invalid integer in %s", envKey))
		}
		fv.SetInt(n)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := strconv.ParseUint(raw, 10, fv.Type().Bits())
		if err != nil {
			return errx.Wrap(err, errx.CodeInvalidArgument, fmt.Sprintf("invalid uint in %s", envKey))
		}
		fv.SetUint(n)
	case reflect.Float32, reflect.Float64:
		f, err := strconv.ParseFloat(raw, fv.Type().Bits())
		if err != nil {
			return errx.Wrap(err, errx.CodeInvalidArgument, fmt.Sprintf("invalid float in %s", envKey))
		}
		fv.SetFloat(f)
	case reflect.Slice:
		if fv.Type().Elem().Kind() == reflect.String {
			if strings.TrimSpace(raw) == "" {
				fv.Set(reflect.MakeSlice(fv.Type(), 0, 0))
				return nil
			}
			parts := strings.Split(raw, ",")
			out := make([]string, 0, len(parts))
			for _, p := range parts {
				if trimmed := strings.TrimSpace(p); trimmed != "" {
					out = append(out, trimmed)
				}
			}
			fv.Set(reflect.ValueOf(out))
			return nil
		}
	}
	return nil
}

func validateAny[T any](v T) error {
	if val, ok := any(v).(Validator); ok {
		return val.Validate()
	}
	if val, ok := any(&v).(Validator); ok {
		return val.Validate()
	}
	return nil
}

// Store holds an immutable configuration snapshot via atomic.Pointer for
// zero-contention reads on hot request paths and validated atomic updates.
type Store[T any] struct {
	ptr       atomic.Pointer[T]
	mu        sync.Mutex
	listeners []func(prev, next T)
}

// NewStore initializes an atomic configuration Store after validating initial.
func NewStore[T any](initial T) (*Store[T], error) {
	if err := validateAny(initial); err != nil {
		return nil, err
	}
	s := &Store[T]{}
	cp := initial
	s.ptr.Store(&cp)
	return s, nil
}

// Get returns the current configuration value without locking.
func (s *Store[T]) Get() T {
	return *s.ptr.Load()
}

// Update validates next, swaps it atomically, and notifies registered listeners.
func (s *Store[T]) Update(next T) error {
	if err := validateAny(next); err != nil {
		return err
	}
	s.mu.Lock()
	prev := *s.ptr.Load()
	cp := next
	s.ptr.Store(&cp)
	cbs := make([]func(prev, next T), len(s.listeners))
	copy(cbs, s.listeners)
	s.mu.Unlock()

	for _, fn := range cbs {
		fn(prev, next)
	}
	return nil
}

// OnChange registers a callback invoked after each validated Update.
func (s *Store[T]) OnChange(fn func(prev, next T)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.listeners = append(s.listeners, fn)
}
