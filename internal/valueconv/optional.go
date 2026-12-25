package valueconv

import "encoding/json"

// Optional is a JSON field that tells apart being left out, which keeps the
// stored value, from being null, which clears it.
type Optional[T any] struct {
	Set   bool
	Value *T
}

func Some[T any](value T) Optional[T] { return Optional[T]{Set: true, Value: &value} }

// UnmarshalJSON runs only when the field is present, null included.
func (o *Optional[T]) UnmarshalJSON(data []byte) error {
	o.Set, o.Value = true, nil
	return json.Unmarshal(data, &o.Value)
}

func (o Optional[T]) MarshalJSON() ([]byte, error) { return json.Marshal(o.Value) }

// IsZero lets omitzero drop a field that was left out.
func (o Optional[T]) IsZero() bool { return !o.Set }
