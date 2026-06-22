package main

import (
	"fmt"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

type Option[A any] interface{ isOption() }

type OptionSome[A any] struct {
	Value A
}

func (OptionSome[A]) isOption() {}

type OptionNone[A any] struct {
}

func (OptionNone[A]) isOption() {}

type Tuple2[T0 any, T1 any] struct {
	F0 T0
	F1 T1
}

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
	}
	return fmt.Sprintf("%v", rv.Interface())
}

func reiShowStruct(rv reflect.Value) string {
	name := rv.Type().Name()
	switch {
	case strings.HasPrefix(name, "OptionSome"):
		return "Some(" + reiShow(rv.FieldByName("Value").Interface()) + ")"
	case strings.HasPrefix(name, "OptionNone"):
		return "None"
	case strings.HasPrefix(name, "ResultOk"):
		return "Ok(" + reiShow(rv.FieldByName("Value").Interface()) + ")"
	case strings.HasPrefix(name, "ResultErr"):
		return "Err(" + reiShow(rv.FieldByName("Error").Interface()) + ")"
	case strings.HasPrefix(name, "Tuple"):
		parts := make([]string, rv.NumField())
		for i := range parts {
			parts[i] = reiShow(rv.Field(i).Interface())
		}
		return "(" + strings.Join(parts, ", ") + ")"
	}
	t := rv.Type()
	parts := make([]string, rv.NumField())
	for i := range parts {
		parts[i] = reiLowerFirst(t.Field(i).Name) + ": " + reiShow(rv.Field(i).Interface())
	}
	if base, _, ok := strings.Cut(name, "["); ok {
		name = base // drop generic type arguments from the displayed name
	}
	if len(parts) == 0 {
		return name
	}
	return name + "{" + strings.Join(parts, ", ") + "}"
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

//line debug.rei:1:1
type Point struct {
	X int
	Y int
}

//line debug.rei:3:1
type Shape interface{ isShape() }

type ShapeCircle struct {
	Radius float64
}

func (ShapeCircle) isShape() {}

type ShapeRect struct {
	W float64
	H float64
}

func (ShapeRect) isShape() {}

//line debug.rei:5:1
func main() {
	p := Point{X: 1, Y: 2}
	s := ShapeRect{3.0, 4.0}
	opt := OptionSome[int]{42}
	pair := Tuple2[int, string]{7, "hi"}
	xs := []int{10, 20, 30}
	os.Stderr.WriteString(reiShow(p) + "\n")
	os.Stderr.WriteString(reiShow(opt) + "\n")
	os.Stderr.WriteString(reiShow(pair) + "\n")
	os.Stderr.WriteString(reiShow(xs) + "\n")
	os.Stderr.WriteString("shape=" + reiShow(s) + " list=" + reiShow(xs) + "")
	os.Stderr.WriteString("literal {braces} and value " + reiShow(p) + "")
}
