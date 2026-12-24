package apiclient

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestDataWO(t *testing.T) {
	obj := &APIObject{}
	if err := obj.SetDataWO(`{"auth":{"password":"secret"},"token":"t"}`); err != nil {
		t.Fatal(err)
	}

	payload := map[string]interface{}{"name": "db", "auth": map[string]interface{}{"user": "monitor"}}
	b, err := obj.withDataWO(payload)
	if err != nil {
		t.Fatal(err)
	}
	var sent map[string]interface{}
	if err := json.Unmarshal(b, &sent); err != nil {
		t.Fatal(err)
	}
	want := map[string]interface{}{"name": "db", "token": "t", "auth": map[string]interface{}{"user": "monitor", "password": "secret"}}
	if !reflect.DeepEqual(sent, want) {
		t.Fatalf("sent %v, want %v", sent, want)
	}
	if _, ok := payload["token"]; ok {
		t.Fatal("withDataWO changed the payload")
	}

	wantKeys := map[string]interface{}{"auth": map[string]interface{}{"password": nil}, "token": nil}
	if !reflect.DeepEqual(obj.GetDataWOKeys(), wantKeys) {
		t.Fatalf("keys %v, want %v", obj.GetDataWOKeys(), wantKeys)
	}

	// The server echoes everything; only the write-only leaves go.
	removeKeys(sent, obj.GetDataWOKeys(), payload)
	if want := map[string]interface{}{"name": "db", "auth": map[string]interface{}{"user": "monitor"}}; !reflect.DeepEqual(sent, want) {
		t.Fatalf("after removeKeys %v, want %v", sent, want)
	}
}

func TestRemoveKeysPrunesEmptiedObjects(t *testing.T) {
	keys := map[string]interface{}{"creds": map[string]interface{}{"password": nil}, "opts": map[string]interface{}{"token": nil}}
	doc := map[string]interface{}{
		"name":  "db",
		"creds": map[string]interface{}{"password": "x"},
		"opts":  map[string]interface{}{"token": "y"},
		"empty": map[string]interface{}{},
	}
	// opts is in data, so it stays as {}; creds only existed for data_wo.
	removeKeys(doc, keys, map[string]interface{}{"name": "db", "opts": map[string]interface{}{}})
	want := map[string]interface{}{"name": "db", "opts": map[string]interface{}{}, "empty": map[string]interface{}{}}
	if !reflect.DeepEqual(doc, want) {
		t.Fatalf("got %v, want %v", doc, want)
	}
}

func TestDataWOInvalid(t *testing.T) {
	obj := &APIObject{}
	if err := obj.SetDataWO(`not json`); err == nil {
		t.Fatal("want an error for invalid JSON")
	}
	if err := obj.SetDataWO(""); err != nil || obj.dataWO != nil {
		t.Fatalf("empty data_wo should be a no-op, got %v", err)
	}
}
