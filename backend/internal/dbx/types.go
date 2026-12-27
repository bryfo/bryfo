package dbx

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// TimeFormatUTC is a fixed-width UTC RFC3339Nano layout whose lexicographical order
// strictly equals chronological order in SQLite TEXT columns.
const TimeFormatUTC = "2006-01-02T15:04:05.000000000Z"

// NowUTC returns the current UTC timestamp truncated to microseconds for PG/SQLite parity.
func NowUTC() time.Time {
	return time.Now().UTC().Truncate(time.Microsecond)
}

// FormatTimeUTC formats t into fixed-width sortable UTC RFC3339Nano text.
func FormatTimeUTC(t time.Time) string {
	return t.UTC().Format(TimeFormatUTC)
}

// ParseTimeUTC parses timestamps stored by either SQLite or PostgreSQL drivers.
func ParseTimeUTC(raw any) (time.Time, error) {
	switch v := raw.(type) {
	case time.Time:
		return v.UTC(), nil
	case []byte:
		return parseTimeString(string(v))
	case string:
		return parseTimeString(v)
	default:
		return time.Time{}, fmt.Errorf("dbx: unsupported time source type %T", raw)
	}
}

func parseTimeString(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, nil
	}
	layouts := []string{
		TimeFormatUTC,
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
		"2006-01-02",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("dbx: cannot parse timestamp %q", s)
}

// Time is a cross-database UTC timestamp value type.
type Time struct {
	Time time.Time
}

func (t Time) Value() (driver.Value, error) {
	return FormatTimeUTC(t.Time), nil
}

func (t *Time) Scan(src any) error {
	if src == nil {
		t.Time = time.Time{}
		return nil
	}
	parsed, err := ParseTimeUTC(src)
	if err != nil {
		return err
	}
	t.Time = parsed
	return nil
}

// UUID is a cross-database UUID value type (native UUID on PG, lowercase TEXT on SQLite).
type UUID struct {
	UUID uuid.UUID
}

func (u UUID) Value() (driver.Value, error) {
	return u.UUID.String(), nil
}

func (u *UUID) Scan(src any) error {
	if src == nil {
		u.UUID = uuid.Nil
		return nil
	}
	switch v := src.(type) {
	case string:
		parsed, err := uuid.Parse(strings.TrimSpace(v))
		if err != nil {
			return err
		}
		u.UUID = parsed
		return nil
	case []byte:
		if len(v) == 16 {
			parsed, err := uuid.FromBytes(v)
			if err != nil {
				return err
			}
			u.UUID = parsed
			return nil
		}
		parsed, err := uuid.Parse(strings.TrimSpace(string(v)))
		if err != nil {
			return err
		}
		u.UUID = parsed
		return nil
	default:
		return fmt.Errorf("dbx.UUID: unsupported scan type %T", src)
	}
}

// JSON stores arbitrary strongly-typed JSON values across PG JSONB and SQLite TEXT.
type JSON[T any] struct {
	Val T
}

func (j JSON[T]) Value() (driver.Value, error) {
	raw, err := json.Marshal(j.Val)
	if err != nil {
		return nil, err
	}
	return string(raw), nil
}

func (j *JSON[T]) Scan(src any) error {
	var zero T
	if src == nil {
		j.Val = zero
		return nil
	}
	var raw []byte
	switch v := src.(type) {
	case []byte:
		raw = v
	case string:
		raw = []byte(v)
	default:
		return fmt.Errorf("dbx.JSON: unsupported scan type %T", src)
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		j.Val = zero
		return nil
	}
	return json.Unmarshal(raw, &j.Val)
}

// StringSlice stores []string as a portable JSON array string on SQLite and handles PG TEXT[] / JSON.
type StringSlice []string

func (s StringSlice) Value() (driver.Value, error) {
	if s == nil {
		return "[]", nil
	}
	raw, err := json.Marshal([]string(s))
	if err != nil {
		return nil, err
	}
	return string(raw), nil
}

func (s *StringSlice) Scan(src any) error {
	out, err := decodeStringSlice(src)
	if err != nil {
		return err
	}
	*s = out
	return nil
}

func decodeStringSlice(src any) ([]string, error) {
	if src == nil {
		return []string{}, nil
	}
	switch v := src.(type) {
	case []string:
		return v, nil
	case []byte:
		return parseStringSliceRaw(string(v))
	case string:
		return parseStringSliceRaw(v)
	default:
		return nil, fmt.Errorf("dbx.StringSlice: unsupported scan type %T", src)
	}
}

func parseStringSliceRaw(raw string) ([]string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "[]" || trimmed == "{}" {
		return []string{}, nil
	}
	if strings.HasPrefix(trimmed, "[") {
		var out []string
		if err := json.Unmarshal([]byte(trimmed), &out); err != nil {
			return nil, err
		}
		if out == nil {
			return []string{}, nil
		}
		return out, nil
	}
	// Tolerate PostgreSQL text-array literal `{a,b}` if ever encountered.
	if strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}") {
		inner := trimmed[1 : len(trimmed)-1]
		if inner == "" {
			return []string{}, nil
		}
		parts := strings.Split(inner, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			p = strings.TrimSpace(p)
			p = strings.Trim(p, `"`)
			out = append(out, p)
		}
		return out, nil
	}
	return nil, fmt.Errorf("dbx.StringSlice: invalid encoded slice %q", raw)
}

// UUIDSlice stores []uuid.UUID as a portable JSON array string.
type UUIDSlice []uuid.UUID

func (s UUIDSlice) Value() (driver.Value, error) {
	if len(s) == 0 {
		return "[]", nil
	}
	strs := make([]string, len(s))
	for i, id := range s {
		strs[i] = id.String()
	}
	raw, err := json.Marshal(strs)
	if err != nil {
		return nil, err
	}
	return string(raw), nil
}

func (s *UUIDSlice) Scan(src any) error {
	out, err := decodeUUIDSlice(src)
	if err != nil {
		return err
	}
	*s = out
	return nil
}

func decodeUUIDSlice(src any) ([]uuid.UUID, error) {
	if src == nil {
		return []uuid.UUID{}, nil
	}
	if existing, ok := src.([]uuid.UUID); ok {
		return existing, nil
	}
	strs, err := decodeStringSlice(src)
	if err != nil {
		return nil, err
	}
	out := make([]uuid.UUID, 0, len(strs))
	for _, item := range strs {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		id, err := uuid.Parse(item)
		if err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, nil
}
