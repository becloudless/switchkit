// Package mikrotiktest backs MikroTik wire pages with memory, so the common
// MikroTik driver can be tested with the real generated page structs and no
// switch.
package mikrotiktest

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/becloudless/switchkit/boards/common/mikrotik"
)

// Page returns a wire page backed by *v. Reads and writes go through JSON, the
// way the switch does, so a driver that edits a page it read cannot change the
// stored one before it writes.
func Page[T any](v *T) mikrotik.Page {
	return mikrotik.Page{
		Get: func(context.Context) (any, error) {
			var c T
			if err := roundTrip(v, &c); err != nil {
				return nil, err
			}
			return &c, nil
		},
		Put: func(_ context.Context, page any) error {
			p, ok := page.(*T)
			if !ok {
				return fmt.Errorf("mikrotiktest: page is a %T, want %T", page, v)
			}
			var c T
			if err := roundTrip(p, &c); err != nil {
				return err
			}
			*v = c
			return nil
		},
	}
}

func roundTrip(from, to any) error {
	b, err := json.Marshal(from)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, to)
}
