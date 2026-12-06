package tool

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

// 参数校验失败时返回的稳定错误码（docs/error-codes.md 6.3、ai-tools.md 1.2）。
const (
	// CodeToolCallInvalid 表示结构不合法：不是对象、缺必填字段、出现未知字段。
	CodeToolCallInvalid = "AI_TOOL_CALL_INVALID"
	// CodeInputInvalidType 表示字段 JSON 类型不符合 Schema。
	CodeInputInvalidType = "INPUT_INVALID_TYPE"
	// CodeInputOutOfRange 表示数值越界、枚举未命中、长度不足或数组项过多。
	CodeInputOutOfRange = "INPUT_OUT_OF_RANGE"
	// CodeInputTooLong 表示字符串超长。
	CodeInputTooLong = "INPUT_TOO_LONG"
	// CodeInputUnsafeContent 表示字符串含控制字符或非法 UTF-8。
	CodeInputUnsafeContent = "INPUT_UNSAFE_CONTENT"
)

// ErrCodeOf 提取校验错误的稳定错误码；非校验错误返回空字符串。
func ErrCodeOf(err error) string {
	var verr *ValidationError
	if errors.As(err, &verr) {
		return verr.Code
	}
	return ""
}

// ValidationError 是一次参数校验失败。
//
// Reason 只写入服务端日志与测试断言，不进入用户回复：用户看到的是按错误码渲染的
// 中文提示（docs/error-codes.md 第 10 节），避免把内部结构泄露给模型或用户。
type ValidationError struct {
	Code   string
	Field  string
	Reason string
}

// Error 实现 error。字段名只含注册表内的名字，不含用户输入的值。
func (e *ValidationError) Error() string {
	if e.Field == "" {
		return fmt.Sprintf("tool: %s: %s", e.Code, e.Reason)
	}
	return fmt.Sprintf("tool: %s: field %q: %s", e.Code, e.Field, e.Reason)
}

func invalid(code, field, reason string) *ValidationError {
	return &ValidationError{Code: code, Field: field, Reason: reason}
}

// Kind 是参数取值类型；只支持 V1.0 实际用到的四种。
type Kind int

const (
	// KindString 是 string。
	KindString Kind = iota
	// KindInteger 是 JSON 整数（不接受 1.0、1e3 或字符串数字）。
	KindInteger
	// KindBoolean 是 bool。
	KindBoolean
	// KindIntArray 是整数数组。
	KindIntArray
)

// Field 是一个参数定义。
type Field struct {
	Name      string
	Kind      Kind
	Required  bool
	Enum      []string
	MinLength int
	MaxLength int
	Minimum   int64
	Maximum   int64
	MaxItems  int
	// ItemMinimum 是整数数组每个元素的下限。
	ItemMinimum int64
	Default     any
	HasDefault  bool
}

// Schema 是工具参数的对象结构；additionalProperties 恒为 false。
type Schema struct {
	Fields []Field
	// MinProperties 用于 wp_update_post：除 post_id 外至少再提供一个字段。
	MinProperties int
}

// JSON 把 Schema 渲染成提示词里的 JSON Schema 片段（子集）。
func (s Schema) JSON() string {
	properties := make(map[string]any, len(s.Fields))
	required := make([]string, 0, len(s.Fields))
	for _, field := range s.Fields {
		properties[field.Name] = field.jsonSchema()
		if field.Required {
			required = append(required, field.Name)
		}
	}
	document := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties":           properties,
	}
	if len(required) > 0 {
		document["required"] = required
	}
	if s.MinProperties > 0 {
		document["minProperties"] = s.MinProperties
	}
	return marshal(document)
}

func (f Field) jsonSchema() map[string]any {
	out := map[string]any{}
	switch f.Kind {
	case KindString:
		out["type"] = "string"
		if f.MinLength > 0 {
			out["minLength"] = f.MinLength
		}
		if f.MaxLength > 0 {
			out["maxLength"] = f.MaxLength
		}
		if len(f.Enum) > 0 {
			out["enum"] = f.Enum
		}
	case KindInteger:
		out["type"] = "integer"
		if f.Minimum > 0 {
			out["minimum"] = f.Minimum
		}
		if f.Maximum > 0 {
			out["maximum"] = f.Maximum
		}
	case KindBoolean:
		out["type"] = "boolean"
	case KindIntArray:
		out["type"] = "array"
		items := map[string]any{"type": "integer"}
		if f.ItemMinimum > 0 {
			items["minimum"] = f.ItemMinimum
		}
		out["items"] = items
		if f.MaxItems > 0 {
			out["maxItems"] = f.MaxItems
		}
	}
	if f.HasDefault {
		out["default"] = f.Default
	}
	return out
}

// Args 是规范化后的工具参数：只含 Schema 声明的字段，缺失项已填默认值。
type Args struct {
	values map[string]any
}

// String 返回字符串参数；不存在时返回空字符串。
func (a Args) String(name string) string {
	value, _ := a.values[name].(string)
	return value
}

// Int 返回整数参数；不存在时返回 0。
func (a Args) Int(name string) int64 {
	value, _ := a.values[name].(int64)
	return value
}

// Bool 返回布尔参数；不存在时返回 false。
func (a Args) Bool(name string) bool {
	value, _ := a.values[name].(bool)
	return value
}

// Ints 返回整数数组参数；不存在时返回 nil。
func (a Args) Ints(name string) []int64 {
	value, _ := a.values[name].([]int64)
	return value
}

// Lookup 返回原始规范化值，用于审计与调试。
func (a Args) Lookup(name string) (any, bool) {
	value, ok := a.values[name]
	return value, ok
}

// Len 返回参数个数（含默认值填充项）。
func (a Args) Len() int { return len(a.values) }

// CanonicalJSON 输出键排序、无多余空白的规范化 JSON，用于计算参数哈希。
//
// encoding/json 对 map 键排序，正好满足 docs/ai-tools.md 1.4 的 canonical_json 要求。
func (a Args) CanonicalJSON() string {
	document := make(map[string]any, len(a.values))
	for name, value := range a.values {
		document[name] = value
	}
	return marshal(document)
}

// forbiddenFields 是模型绝对不能提供的字段（docs/ai-tools.md 第 3 节）。
// 这些字段没有出现在任何 Schema 里，所以也会被“未知字段”规则拒绝；
// 单独列出是为了给出更明确的拒绝原因，便于排查提示词泄露。
var forbiddenFields = map[string]bool{

	"principal_id": true,
	"user_id":      true,
	"credential":   true,
	"token":        true,
	"password":     true,
	"confirmed":    true,
}

// ParseArguments 校验并规范化工具参数。
//
// raw 为 nil、空或 JSON null 时按空对象处理。所有失败都返回 *ValidationError，
// 其 Code 可直接映射到用户可见的错误码。
func (d Definition) ParseArguments(raw json.RawMessage) (Args, error) {
	decoded, err := decodeObject(raw)
	if err != nil {
		return Args{}, err
	}

	defined := make(map[string]Field, len(d.Schema.Fields))
	for _, field := range d.Schema.Fields {
		defined[field.Name] = field
	}
	for name := range decoded {
		if forbiddenFields[name] {
			return Args{}, invalid(CodeToolCallInvalid, name,
				"principal/site/credential fields are injected by relay and must not be provided")
		}
		if _, ok := defined[name]; !ok {
			return Args{}, invalid(CodeToolCallInvalid, name, "unknown field")
		}
	}
	if len(decoded) < d.Schema.MinProperties {
		return Args{}, invalid(CodeToolCallInvalid, "",
			fmt.Sprintf("at least %d fields are required", d.Schema.MinProperties))
	}

	values := make(map[string]any, len(d.Schema.Fields))
	for _, field := range d.Schema.Fields {
		rawValue, present := decoded[field.Name]
		if !present || rawValue == nil {
			if field.Required {
				return Args{}, invalid(CodeToolCallInvalid, field.Name, "required field is missing")
			}
			if field.HasDefault {
				values[field.Name] = field.Default
			}
			continue
		}
		value, verr := field.validate(rawValue)
		if verr != nil {
			return Args{}, verr
		}
		values[field.Name] = value
	}
	return Args{values: values}, nil
}

// decodeObject 把参数载荷解析为对象，并拒绝尾随内容。
func decodeObject(raw json.RawMessage) (map[string]any, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return map[string]any{}, nil
	}
	// 模型偶尔把参数序列化成字符串（"{\"title\":\"x\"}"），先解包再解析。
	if len(trimmed) > 1 && trimmed[0] == '"' {
		var inner string
		if err := json.Unmarshal(trimmed, &inner); err == nil {
			trimmed = bytes.TrimSpace([]byte(inner))
			if len(trimmed) == 0 {
				return map[string]any{}, nil
			}
		}
	}

	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.UseNumber()
	var decoded map[string]any
	if err := decoder.Decode(&decoded); err != nil {
		return nil, invalid(CodeToolCallInvalid, "", "arguments must be a JSON object")
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, invalid(CodeToolCallInvalid, "", "arguments must contain a single JSON object")
	}
	if decoded == nil {
		return map[string]any{}, nil
	}
	return decoded, nil
}

// validate 按字段定义校验一个取值。
func (f Field) validate(raw any) (any, error) {
	switch f.Kind {
	case KindString:
		return f.validateString(raw)
	case KindInteger:
		return f.validateInteger(raw)
	case KindBoolean:
		value, ok := raw.(bool)
		if !ok {
			return nil, invalid(CodeInputInvalidType, f.Name, "must be a boolean")
		}
		return value, nil
	case KindIntArray:
		return f.validateIntArray(raw)
	default:
		return nil, invalid(CodeInputInvalidType, f.Name, "unsupported field kind")
	}
}

func (f Field) validateString(raw any) (any, error) {
	value, ok := raw.(string)
	if !ok {
		return nil, invalid(CodeInputInvalidType, f.Name, "must be a string")
	}
	if !utf8.ValidString(value) {
		return nil, invalid(CodeInputUnsafeContent, f.Name, "must be valid UTF-8")
	}
	for _, r := range value {
		if r == '\n' || r == '\t' {
			continue
		}
		if r < 0x20 || r == 0x7f {
			return nil, invalid(CodeInputUnsafeContent, f.Name, "must not contain control characters")
		}
	}
	runes := utf8.RuneCountInString(value)
	if f.MaxLength > 0 && runes > f.MaxLength {
		return nil, invalid(CodeInputTooLong, f.Name,
			fmt.Sprintf("must be at most %d characters", f.MaxLength))
	}
	if f.MinLength > 0 && runes < f.MinLength {
		return nil, invalid(CodeInputOutOfRange, f.Name,
			fmt.Sprintf("must be at least %d characters", f.MinLength))
	}
	if len(f.Enum) > 0 {
		matched := false
		for _, candidate := range f.Enum {
			if value == candidate {
				matched = true
				break
			}
		}
		if !matched {
			return nil, invalid(CodeInputOutOfRange, f.Name,
				"must be one of "+strings.Join(f.Enum, ", "))
		}
	}
	return value, nil
}

func (f Field) validateInteger(raw any) (any, error) {
	number, ok := raw.(json.Number)
	if !ok {
		return nil, invalid(CodeInputInvalidType, f.Name, "must be an integer")
	}
	parsed, err := strconv.ParseInt(number.String(), 10, 64)
	if err != nil {
		return nil, invalid(CodeInputInvalidType, f.Name, "must be an integer")
	}
	if (f.Minimum != 0 || f.Maximum != 0) && (parsed < f.Minimum || (f.Maximum != 0 && parsed > f.Maximum)) {
		return nil, invalid(CodeInputOutOfRange, f.Name, f.rangeReason())
	}
	return parsed, nil
}

func (f Field) rangeReason() string {
	switch {
	case f.Maximum != 0:
		return fmt.Sprintf("must be within %d..%d", f.Minimum, f.Maximum)
	default:
		return fmt.Sprintf("must be at least %d", f.Minimum)
	}
}

func (f Field) validateIntArray(raw any) (any, error) {
	items, ok := raw.([]any)
	if !ok {
		return nil, invalid(CodeInputInvalidType, f.Name, "must be an array of integers")
	}
	if f.MaxItems > 0 && len(items) > f.MaxItems {
		return nil, invalid(CodeInputOutOfRange, f.Name,
			fmt.Sprintf("must contain at most %d items", f.MaxItems))
	}
	out := make([]int64, 0, len(items))
	for _, item := range items {
		number, ok := item.(json.Number)
		if !ok {
			return nil, invalid(CodeInputInvalidType, f.Name, "array items must be integers")
		}
		parsed, err := strconv.ParseInt(number.String(), 10, 64)
		if err != nil {
			return nil, invalid(CodeInputInvalidType, f.Name, "array items must be integers")
		}
		if parsed < f.ItemMinimum {
			return nil, invalid(CodeInputOutOfRange, f.Name,
				fmt.Sprintf("array items must be at least %d", f.ItemMinimum))
		}
		out = append(out, parsed)
	}
	return out, nil
}
