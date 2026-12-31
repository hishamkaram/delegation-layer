package elicitation

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/task/interaction/selection"
)

var (
	errShape    = errors.New("not a form")
	errKind     = errors.New("unknown kind of field")
	errRequired = errors.New("required field is not in the form")
)

type requestSchema struct {
	Type        string          `json:"type"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	Properties  json.RawMessage `json:"properties"`
	Required    []string        `json:"required"`
	Meta        json.RawMessage `json:"_meta"`
}

type property struct {
	Type        string          `json:"type"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	Enum        []string        `json:"enum"`
	OneOf       []namedOption   `json:"oneOf"`
	Items       *propertyItems  `json:"items"`
	MinItems    *int            `json:"minItems"`
	MaxItems    *int            `json:"maxItems"`
	Default     json.RawMessage `json:"default"`
	Meta        json.RawMessage `json:"_meta"`
}

type propertyItems struct {
	Type  string          `json:"type"`
	Enum  []string        `json:"enum"`
	AnyOf []namedOption   `json:"anyOf"`
	Meta  json.RawMessage `json:"_meta"`
}

type namedOption struct {
	Const       string          `json:"const"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	Meta        json.RawMessage `json:"_meta"`
}

func decode(raw []byte) (Form, error) {
	// The request itself may carry members that do not change the answer, such as
	// the tool call it belongs to. Only the schema decides what is valid.
	var envelope struct {
		Message *string         `json:"message"`
		Schema  json.RawMessage `json:"requestedSchema"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return Form{}, err
	}
	if envelope.Message == nil {
		return Form{}, errShape
	}
	var schema requestSchema
	if err := decodeStrict(envelope.Schema, &schema); err != nil {
		return Form{}, err
	}
	if schema.Type != "object" {
		return Form{}, errShape
	}
	fields, err := decodeProperties(schema.Properties)
	if err != nil {
		return Form{}, err
	}
	form := Form{Intro: joinLines(*envelope.Message, schema.Title, schema.Description), Fields: fields}
	for _, name := range schema.Required {
		index := slices.IndexFunc(form.Fields, func(field Field) bool { return field.Key == name })
		if index < 0 {
			return Form{}, errRequired
		}
		form.Fields[index].Required = true
	}
	return form, nil
}

// decodeProperties keeps the provider's order, which a map would lose.
func decodeProperties(raw json.RawMessage) ([]Field, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if opening, err := decoder.Token(); err != nil || opening != json.Delim('{') {
		return nil, errShape
	}
	var fields []Field
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		key, ok := token.(string)
		if !ok {
			return nil, errShape
		}
		var value json.RawMessage
		if err = decoder.Decode(&value); err != nil {
			return nil, err
		}
		field, err := decodeField(key, value)
		if err != nil {
			return nil, fmt.Errorf("field %q: %w", key, err)
		}
		fields = append(fields, field)
	}
	if len(fields) == 0 {
		return nil, errShape
	}
	return fields, nil
}

func decodeField(key string, raw json.RawMessage) (Field, error) {
	var native property
	if err := decodeStrict(raw, &native); err != nil {
		return Field{}, err
	}
	field := Field{Key: key, Title: native.Title, Description: native.Description}
	switch {
	case native.Type == "string" && native.Items == nil && native.MinItems == nil && native.MaxItems == nil:
		return decodeStringField(field, native)
	case native.Type == "array" && native.Items != nil && native.Enum == nil && native.OneOf == nil:
		return decodeListField(field, native)
	default:
		return Field{}, errKind
	}
}

func decodeStringField(field Field, native property) (Field, error) {
	field.Kind = Text
	if native.Enum != nil || native.OneOf != nil {
		options, err := decodeOptions(native.Enum, native.OneOf)
		if err != nil {
			return Field{}, err
		}
		field.Kind, field.Options = One, options
	}
	if absent(native.Default) {
		return field, nil
	}
	var value string
	if err := json.Unmarshal(native.Default, &value); err != nil {
		return Field{}, err
	}
	field.Default = []string{value}
	return field, nil
}

func decodeListField(field Field, native property) (Field, error) {
	if native.Items.Type != "" && native.Items.Type != "string" {
		return Field{}, errKind
	}
	options, err := decodeOptions(native.Items.Enum, native.Items.AnyOf)
	if err != nil {
		return Field{}, err
	}
	field.Kind, field.Options = Several, options
	if native.MinItems != nil {
		field.Limit.Min = *native.MinItems
	}
	if native.MaxItems != nil {
		// Zero means no bound in a Limit, but here it forbids every answer.
		if *native.MaxItems == 0 {
			return Field{}, selection.ErrInvalid
		}
		field.Limit.Max = *native.MaxItems
	}
	if absent(native.Default) {
		return field, nil
	}
	return field, json.Unmarshal(native.Default, &field.Default)
}

func decodeOptions(values []string, named []namedOption) ([]Option, error) {
	if (values != nil) == (named != nil) {
		return nil, errKind
	}
	options := make([]Option, 0, len(values)+len(named))
	for _, value := range values {
		options = append(options, Option{Value: value, Label: value})
	}
	for _, option := range named {
		label := option.Title
		if label == "" {
			label = option.Const
		}
		options = append(options, Option{Value: option.Const, Label: label, Description: option.Description})
	}
	return options, nil
}

func decodeStrict(raw json.RawMessage, into any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	return decoder.Decode(into)
}

func absent(raw json.RawMessage) bool { return len(raw) == 0 || string(raw) == "null" }

// joinLines puts each different nonblank text on its own line.
func joinLines(texts ...string) string {
	var lines []string
	for _, text := range texts {
		if text = strings.TrimSpace(text); text != "" && !slices.Contains(lines, text) {
			lines = append(lines, text)
		}
	}
	return strings.Join(lines, "\n")
}
