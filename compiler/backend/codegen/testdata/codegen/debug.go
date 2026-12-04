package main

import (
	"fmt"
	"os"
	"reflect"
	"rei.dev/std/option"
	"rei.dev/std/tuple"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

type Option[A any] = option.Option[A]
type OptionSome[A any] = option.OptionSome[A]
type OptionNone[A any] = option.OptionNone[A]

type Tuple2[T0 any, T1 any] = tuple.Tuple2[T0, T1]

func reiShow(v any) string {
	switch x := v.(type) {
	case nil:
		return "()"
	case bool:
		if x {
			return "true"
		}
		return "false"
	case int:
		return strconv.Itoa(x)
	case byte:
		return strconv.Itoa(int(x))
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	case string:
		return strconv.Quote(x)
	case struct{}:
		return "()"
	}
	return reiShowReflect(reflect.ValueOf(v))
}

func reiShowReflect(rv reflect.Value) string {
	if !rv.IsValid() {
		return "()"
	}
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		parts := make([]string, rv.Len())
		for i := range parts {
			parts[i] = reiShow(rv.Index(i).Interface())
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case reflect.Map:
		parts := make([]string, 0, rv.Len())
		for _, k := range rv.MapKeys() {
			parts = append(parts, reiShow(k.Interface())+": "+reiShow(rv.MapIndex(k).Interface()))
		}
		sort.Strings(parts)
		return "{" + strings.Join(parts, ", ") + "}"
	case reflect.Pointer:
		if rv.IsNil() {
			return "nil"
		}
		return "&" + reiShowReflect(rv.Elem())
	case reflect.Struct:
		return reiShowStruct(rv)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(rv.Int(), 10)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return strconv.FormatUint(rv.Uint(), 10)
	case reflect.Float32:
		return strconv.FormatFloat(rv.Float(), 'g', -1, 32)
	case reflect.Float64:
		return strconv.FormatFloat(rv.Float(), 'g', -1, 64)
	case reflect.Bool:
		if rv.Bool() {
			return "true"
		}
		return "false"
	case reflect.String:
		return strconv.Quote(rv.String())
	}
	return fmt.Sprintf("%v", rv.Interface())
}

func reiShowStruct(rv reflect.Value) string {
	name := rv.Type().Name()
	switch {
	case strings.HasPrefix(name, "OptionSome"):
		return "Some(" + reiShow(rv.FieldByName("F0").Interface()) + ")"
	case strings.HasPrefix(name, "OptionNone"):
		return "None"
	case strings.HasPrefix(name, "ResultOk"):
		return "Ok(" + reiShow(rv.FieldByName("F0").Interface()) + ")"
	case strings.HasPrefix(name, "ResultErr"):
		return "Err(" + reiShow(rv.FieldByName("F0").Interface()) + ")"
	case strings.HasPrefix(name, "Tuple"):
		parts := make([]string, rv.NumField())
		for i := range parts {
			parts[i] = reiShow(rv.Field(i).Interface())
		}
		return "(" + strings.Join(parts, ", ") + ")"
	}
	t := rv.Type()
	if base, _, ok := strings.Cut(name, "["); ok {
		name = base // drop generic type arguments from the displayed name
	}
	if rv.NumField() == 0 {
		return name
	}
	parts := make([]string, rv.NumField())
	// A positional variant struct (fields F0, F1, …) shows as Name(v0, …); a
	// record shows with its field labels.
	if reiPositionalFields(t) {
		for i := range parts {
			parts[i] = reiShow(rv.Field(i).Interface())
		}
		return name + "(" + strings.Join(parts, ", ") + ")"
	}
	for i := range parts {
		parts[i] = reiLowerFirst(t.Field(i).Name) + ": " + reiShow(rv.Field(i).Interface())
	}
	return name + "{" + strings.Join(parts, ", ") + "}"
}

func reiPositionalFields(t reflect.Type) bool {
	for i := 0; i < t.NumField(); i++ {
		if t.Field(i).Name != "F"+strconv.Itoa(i) {
			return false
		}
	}
	return true
}

// reiLowerFirst inverts codegen's field export (radius -> Radius), so a record
// prints with its rei field names.
func reiLowerFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	r[0] = unicode.ToLower(r[0])
	return string(r)
}

type Point struct {
	X int
	Y int
}

type Shape interface {
	isShape()
}

type ShapeCircle struct {
	F0 float64
}

func (ShapeCircle) isShape() {
}

type ShapeRect struct {
	F0 float64
	F1 float64
}

func (ShapeRect) isShape() {
}

func main() {
	p := Point{X: 1, Y: 2}
	var s Shape = ShapeRect{3.0, 4.0}
	var opt Option[int] = OptionSome[int]{42}
	pair := Tuple2[int, string]{7, "hi"}
	xs := []int{10, 20, 30}
	os.Stderr.WriteString(reiShow(p) + "\n")
	os.Stderr.WriteString(reiShow(opt) + "\n")
	os.Stderr.WriteString(reiShow(pair) + "\n")
	os.Stderr.WriteString(reiShow(xs) + "\n")
	os.Stderr.WriteString("shape=" + reiShow(s) + " list=" + reiShow(xs) + "")
	os.Stderr.WriteString("literal {braces} and value " + reiShow(p) + "")
}
