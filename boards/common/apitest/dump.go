// Package apitest provides a small reflection-based helper used by each
// board's boards/<board>/test/main.go smoke-test program to dump every
// endpoint a generated oapi-codegen client exposes, without having to
// hand-list each board's endpoints (which differ per board and would go
// stale as boards/<board>'s OpenAPI schema changes).
package apitest

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
)

// DumpAll finds every "Get<Name>WithResponse(ctx, ...RequestEditorFn)
// (*T, error)" method on client via reflection, calls each one, and prints
// its endpoint name, HTTP status code, and decoded JSON body (or the raw
// response body if the response type has no JSON200 field).
func DumpAll(ctx context.Context, client interface{}) {
	v := reflect.ValueOf(client)
	t := v.Type()

	var names []string
	for i := 0; i < t.NumMethod(); i++ {
		name := t.Method(i).Name
		if strings.HasPrefix(name, "Get") && strings.HasSuffix(name, "WithResponse") {
			names = append(names, name)
		}
	}
	sort.Strings(names)

	for _, name := range names {
		endpoint := strings.TrimSuffix(strings.TrimPrefix(name, "Get"), "WithResponse")
		fmt.Printf("=== %s ===\n", endpoint)

		results := v.MethodByName(name).Call([]reflect.Value{reflect.ValueOf(ctx)})
		if errVal := results[1]; !errVal.IsNil() {
			fmt.Printf("error: %v\n\n", errVal.Interface())
			continue
		}

		respPtr := results[0]
		if respPtr.IsNil() {
			fmt.Println("nil response")
			fmt.Println()
			continue
		}
		resp := respPtr.Elem()

		if sc := respPtr.MethodByName("StatusCode"); sc.IsValid() {
			fmt.Printf("status: %d\n", sc.Call(nil)[0].Int())
		}

		if json200 := resp.FieldByName("JSON200"); json200.IsValid() && !json200.IsNil() {
			b, err := json.MarshalIndent(json200.Interface(), "", "  ")
			if err != nil {
				fmt.Printf("error marshaling JSON200: %v\n", err)
			} else {
				fmt.Println(string(b))
			}
		} else if body := resp.FieldByName("Body"); body.IsValid() {
			fmt.Printf("raw body: %s\n", body.Bytes())
		}
		fmt.Println()
	}
}
