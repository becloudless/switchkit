// Package mikrotik is the common driver of the MikroTik SwOS boards.
//
// All six boards (css106p, css318g, css328p, css354, css610g, css610pi) are
// the same kind of device with the same pages (sys, link, fwd, vlan, poe, sfp,
// stats), but each generated client has its own Go types. The generated
// boards/<board>/pages.gen.go hides them behind Pages, and the code here reads
// and writes the fields by their Go names, which the board generators keep
// identical across dialects (Enabled, SpeedControl, VlanReceive, ...). What
// differs between boards is data (Spec): port layout, enum codes, limits.
package mikrotik

import (
	"fmt"
	"reflect"
)

// rec reads and writes the fields of one wire struct (a *LinkPage, a
// VlanItem, ...) by Go name. A field a board does not have, or one the device
// did not send (nil pointer), is "absent": getters return ok=false.
type rec struct{ v reflect.Value }

// recOf wraps a pointer to a struct.
func recOf(page any) rec {
	v := reflect.ValueOf(page)
	if v.Kind() != reflect.Pointer || v.Elem().Kind() != reflect.Struct {
		panic(fmt.Sprintf("mikrotik: want a pointer to a struct, got %T", page))
	}
	return rec{v: v.Elem()}
}

func (r rec) field(name string) (reflect.Value, bool) {
	f := r.v.FieldByName(name)
	if !f.IsValid() || f.Kind() != reflect.Pointer {
		return reflect.Value{}, false
	}
	return f, true
}

// has reports whether the board has the field at all (sent or not).
func (r rec) has(name string) bool {
	_, ok := r.field(name)
	return ok
}

// present reports whether the field exists and the device sent it.
func (r rec) present(name string) bool {
	f, ok := r.field(name)
	return ok && !f.IsNil()
}

// first returns the first of the names the board has, "" when none.
func (r rec) first(names ...string) string {
	for _, n := range names {
		if r.has(n) {
			return n
		}
	}
	return ""
}

func isInt(k reflect.Kind) bool {
	switch k {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return true
	}
	return false
}

// int returns a scalar integer field (*int64, *int32, *EnumType).
func (r rec) int(name string) (int64, bool) {
	f, ok := r.field(name)
	if !ok || f.IsNil() || !isInt(f.Elem().Kind()) {
		return 0, false
	}
	return f.Elem().Int(), true
}

// setInt sets a scalar integer field; false when the board lacks it.
func (r rec) setInt(name string, v int64) bool {
	f, ok := r.field(name)
	if !ok || !isInt(f.Type().Elem().Kind()) {
		return false
	}
	p := reflect.New(f.Type().Elem())
	p.Elem().SetInt(v)
	f.Set(p)
	return true
}

// ints returns a per-port integer array field (*[]int64, *[]EnumType).
func (r rec) ints(name string) ([]int64, bool) {
	f, ok := r.field(name)
	if !ok || f.IsNil() || f.Elem().Kind() != reflect.Slice || !isInt(f.Elem().Type().Elem().Kind()) {
		return nil, false
	}
	s := f.Elem()
	out := make([]int64, s.Len())
	for i := range out {
		out[i] = s.Index(i).Int()
	}
	return out, true
}

// setInts sets a per-port integer array field.
func (r rec) setInts(name string, vals []int64) bool {
	f, ok := r.field(name)
	if !ok || f.Type().Elem().Kind() != reflect.Slice || !isInt(f.Type().Elem().Elem().Kind()) {
		return false
	}
	s := reflect.MakeSlice(f.Type().Elem(), len(vals), len(vals))
	for i, v := range vals {
		s.Index(i).SetInt(v)
	}
	p := reflect.New(f.Type().Elem())
	p.Elem().Set(s)
	f.Set(p)
	return true
}

// strings returns a per-port string array field (*[]string).
func (r rec) strings(name string) ([]string, bool) {
	f, ok := r.field(name)
	if !ok || f.IsNil() || f.Elem().Kind() != reflect.Slice || f.Elem().Type().Elem().Kind() != reflect.String {
		return nil, false
	}
	s := f.Elem()
	out := make([]string, s.Len())
	for i := range out {
		out[i] = s.Index(i).String()
	}
	return out, true
}

// setStrings sets a per-port string array field.
func (r rec) setStrings(name string, vals []string) bool {
	f, ok := r.field(name)
	if !ok || f.Type().Elem().Kind() != reflect.Slice || f.Type().Elem().Elem().Kind() != reflect.String {
		return false
	}
	p := reflect.New(f.Type().Elem())
	p.Elem().Set(reflect.ValueOf(vals))
	f.Set(p)
	return true
}

// str returns a scalar string field (*string).
func (r rec) str(name string) (string, bool) {
	f, ok := r.field(name)
	if !ok || f.IsNil() || f.Elem().Kind() != reflect.String {
		return "", false
	}
	return f.Elem().String(), true
}

// bits returns a bit-packed per-port flag field (bit 0 = port 1) as n bools.
func (r rec) bits(name string, n int) ([]bool, bool) {
	v, ok := r.int(name)
	if !ok {
		return nil, false
	}
	return unpackBits(v, n), true
}

// setBits packs per-port flags into a bit-packed field.
func (r rec) setBits(name string, b []bool) bool {
	return r.setInt(name, packBits(b))
}

func unpackBits(v int64, n int) []bool {
	out := make([]bool, n)
	for i := range out {
		out[i] = v>>uint(i)&1 != 0
	}
	return out
}

func packBits(b []bool) int64 {
	var v int64
	for i, on := range b {
		if on {
			v |= 1 << uint(i)
		}
	}
	return v
}

// setStr sets a scalar string field.
func (r rec) setStr(name, v string) bool {
	f, ok := r.field(name)
	if !ok || f.Type().Elem().Kind() != reflect.String {
		return false
	}
	p := reflect.New(f.Type().Elem())
	p.Elem().SetString(v)
	f.Set(p)
	return true
}
