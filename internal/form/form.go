// Package form holds what the JSON forms have in common that Go and the Rust program both know.
// Text of any bytes is in base64, a list is never null, and what is absent is null.
// Every field is written each time, and content that says anything else than its form can be refused.
package form

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
)

// Bytes is text or content of any bytes, which JSON has in base64.
type Bytes string

// MarshalJSON implements json.Marshaler.
func (text Bytes) MarshalJSON() ([]byte, error) {
	return json.Marshal([]byte(text))
}

// UnmarshalJSON implements json.Unmarshaler.
func (text *Bytes) UnmarshalJSON(written []byte) error {
	var content []byte
	err := json.Unmarshal(written, &content)
	*text = Bytes(content)
	return err
}

// Each returns what convert gives for each of all. The result is never nil, which JSON would have as null.
func Each[From, To any](all []From, convert func(From) To) []To {
	converted := make([]To, 0, len(all))
	for _, one := range all {
		converted = append(converted, convert(one))
	}
	return converted
}

// Texts returns each of texts as it is written.
func Texts(texts []string) []Bytes {
	return Each(texts, func(text string) Bytes { return Bytes(text) })
}

// OrNull returns value as it is written when it may be absent: nil when it is the zero value.
func OrNull[T comparable](value T) *T {
	var absent T
	if value == absent {
		return nil
	}
	return &value
}

// OrZero returns what written leads to, and the zero value when it is nil.
func OrZero[T any](written *T) T {
	if written == nil {
		var absent T
		return absent
	}
	return *written
}

// CheckFields refuses content with a field that read has not, or without one that read has, in any order.
// read must be what was read from content. A field that is there twice is not seen.
func CheckFields(content []byte, read any) error {
	again, err := json.Marshal(read)
	if err != nil {
		return err
	}
	var written, wanted any
	if err := json.Unmarshal(content, &written); err != nil {
		return err
	}
	if err := json.Unmarshal(again, &wanted); err != nil {
		return err
	}
	if !reflect.DeepEqual(written, wanted) {
		return errors.New("a field is unknown or missing, or has a value of a wrong form")
	}
	return nil
}

// Check refuses content that is anything else than read as JSON, but for the space between its parts.
// read must be what was read from content, in a type that has one way to be written.
// A field that is unknown, missing or there twice shows here, and encoding/json takes each without a word.
func Check(content []byte, read any) error {
	again, err := json.Marshal(read)
	if err != nil {
		return err
	}
	var written bytes.Buffer
	if err := json.Compact(&written, content); err != nil {
		return err
	}
	if !bytes.Equal(written.Bytes(), again) {
		return errors.New("a field is unknown, missing, there twice or out of its order, or has a value of a wrong form")
	}
	return nil
}
