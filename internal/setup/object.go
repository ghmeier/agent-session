package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
)

type field struct {
	name  string
	value json.RawMessage
}

type object []field

func parseObject(content []byte) (object, error) {
	if len(bytes.TrimSpace(content)) == 0 {
		return nil, nil
	}
	if !json.Valid(content) {
		return nil, errors.New("it is not valid JSON")
	}
	decoder := json.NewDecoder(bytes.NewReader(content))
	if opening, err := decoder.Token(); err != nil || opening != json.Delim('{') {
		return nil, fmt.Errorf("expected a JSON object, not %v", opening)
	}
	var parsed object
	for decoder.More() {
		name, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		parsed = append(parsed, field{name: name.(string), value: value})
	}
	return parsed, nil
}

func (parsed object) get(name string) json.RawMessage {
	index := slices.IndexFunc(parsed, func(field field) bool { return field.name == name })
	if index < 0 {
		return nil
	}
	return parsed[index].value
}

func (parsed object) read(name string, result any) error {
	if value := parsed.get(name); value != nil {
		return json.Unmarshal(value, result)
	}
	return nil
}

func (parsed object) with(name string, value []byte) object {
	changed := slices.Clone(parsed)
	index := slices.IndexFunc(changed, func(field field) bool { return field.name == name })
	if index < 0 {
		return append(changed, field{name: name, value: value})
	}
	changed[index].value = value
	return changed
}

func (parsed object) encode() []byte {
	var content bytes.Buffer
	content.WriteByte('{')
	for index, field := range parsed {
		if index > 0 {
			content.WriteByte(',')
		}
		name, _ := json.Marshal(field.name)
		content.Write(name)
		content.WriteByte(':')
		content.Write(field.value)
	}
	content.WriteByte('}')
	return content.Bytes()
}

func (parsed object) indented() ([]byte, error) {
	var content bytes.Buffer
	if err := json.Indent(&content, parsed.encode(), "", "  "); err != nil {
		return nil, err
	}
	content.WriteByte('\n')
	return content.Bytes(), nil
}
