package main

import (
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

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

func (self Point) Show() string {
	return reiShow(self)
}

func (self Point) Eq(o Point) bool {
	return reflect.DeepEqual(self, o)
}

type Area interface {
	Area() int
}

type Shape interface {
	isShape()
	Area() int
}

type ShapeSquare struct {
	F0 int
}

func (ShapeSquare) isShape() {
}

type ShapeWide struct {
	F0 int
	F1 int
}

func (ShapeWide) isShape() {
}

func (self *Point) Manhattan() int {
	return self.X + self.Y
}

func reimethod_Shape_area(self Shape) int {
	switch __m1 := self.(type) {
	case ShapeSquare:
		s := __m1.F0
		_ = s
		return s * s
	case ShapeWide:
		w := __m1.F0
		_ = w
		h := __m1.F1
		_ = h
		return w * h
	default:
		panic("unreachable: non-exhaustive match")
	}
}

func (self ShapeSquare) Area() int {
	return reimethod_Shape_area(self)
}

func (self ShapeWide) Area() int {
	return reimethod_Shape_area(self)
}

func main() {
	p := Point{X: 3, Y: 4}
	var sq Shape = ShapeSquare{5}
	fmt.Println(p.Manhattan() + sq.Area())
}
