// Package protocol defines the LSP 3.16 types that the language server uses.
package protocol

import (
	"encoding/json"
)

type Integer = int32

type UInteger = uint32

type Method = string

type IntegerOrString struct {
	Value any // Integer or string
}

func (s IntegerOrString) MarshalJSON() ([]byte, error) {
	return json.Marshal(s.Value) //nolint:wrapcheck // protocol marshaling
}

func (s *IntegerOrString) UnmarshalJSON(data []byte) error {
	var intVal Integer
	if err := json.Unmarshal(data, &intVal); err == nil {
		s.Value = intVal
		return nil
	}
	var strVal string
	if err := json.Unmarshal(data, &strVal); err == nil {
		s.Value = strVal
		return nil
	}
	return json.Unmarshal(data, &s.Value) //nolint:wrapcheck // protocol marshaling
}
