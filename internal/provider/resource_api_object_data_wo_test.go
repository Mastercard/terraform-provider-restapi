package provider

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/Mastercard/terraform-provider-restapi/fakeserver"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

func dataWOConfig(uri, data, dataWO string, version int, extra string) string {
	return fmt.Sprintf(`
provider "restapi" {
  uri = "%s"
}

resource "restapi_object" "Foo" {
  path            = "/api/objects"
  data            = %q
  data_wo         = %q
  data_wo_version = %d
  %s
}
`, uri, data, dataWO, version, extra)
}

// checkNotInState fails if secret appears in any attribute of any resource.
func checkNotInState(secret string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		for name, rs := range s.RootModule().Resources {
			for k, v := range rs.Primary.Attributes {
				if strings.Contains(v, secret) {
					return fmt.Errorf("%s.%s holds the write-only value", name, k)
				}
			}
		}
		return nil
	}
}

func checkServerValue(objects map[string]map[string]interface{}, id, path, want string) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		var v interface{} = objects[id]
		for _, k := range strings.Split(path, ".") {
			m, ok := v.(map[string]interface{})
			if !ok {
				return fmt.Errorf("server object %s has no %s", id, path)
			}
			v = m[k]
		}
		if v != want {
			return fmt.Errorf("server object %s: %s = %v, want %q", id, path, v, want)
		}
		return nil
	}
}

func TestAccRestApiObject_DataWO(t *testing.T) {
	objects := make(map[string]map[string]interface{})
	svr := fakeserver.NewFakeServer(8130, objects, map[string]string{}, true, false, "")
	defer svr.Shutdown()
	uri := "http://127.0.0.1:8130"
	data := `{"id":"1234","name":"db","auth":{"user":"monitor"}}`

	resource.UnitTest(t, resource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		PreCheck:                 func() { svr.StartInBackground() },
		Steps: []resource.TestStep{
			{
				// Merged into nested objects, and stripped from the echoed responses.
				Config: dataWOConfig(uri, data, `{"auth":{"password":"first-secret"}}`, 1, ""),
				Check: resource.ComposeTestCheckFunc(
					checkServerValue(objects, "1234", "auth.password", "first-secret"),
					checkServerValue(objects, "1234", "auth.user", "monitor"),
					resource.TestCheckResourceAttr("restapi_object.Foo", "api_data.name", "db"),
					resource.TestCheckNoResourceAttr("restapi_object.Foo", "data_wo"),
					checkNotInState("first-secret"),
				),
			},
			{
				// Refresh strips the keys too, and a new value alone is not a change.
				Config:   dataWOConfig(uri, data, `{"auth":{"password":"ignored"}}`, 1, ""),
				PlanOnly: true,
			},
			{
				Config: dataWOConfig(uri, data, `{"auth":{"password":"second-secret"}}`, 2, ""),
				Check: resource.ComposeTestCheckFunc(
					checkServerValue(objects, "1234", "auth.password", "second-secret"),
					checkNotInState("second-secret"),
					checkNotInState("first-secret"),
				),
			},
			{
				// An update without a version change does not send data_wo; the fake server replaces the object.
				Config: dataWOConfig(uri, `{"id":"1234","name":"db2","auth":{"user":"monitor"}}`, `{"auth":{"password":"unsent"}}`, 2, ""),
				Check: resource.ComposeTestCheckFunc(
					checkServerValue(objects, "1234", "name", "db2"),
					func(_ *terraform.State) error {
						if auth, _ := objects["1234"]["auth"].(map[string]interface{}); auth["password"] != nil {
							return fmt.Errorf("data_wo was sent without a version change: %v", auth)
						}
						return nil
					},
				),
			},
			{
				// An object that only data_wo fills is removed with its keys, so data does not drift.
				Config: dataWOConfig(uri, `{"id":"1234","name":"db"}`, `{"creds":{"password":"fourth-secret"}}`, 3, ""),
				Check: resource.ComposeTestCheckFunc(
					checkServerValue(objects, "1234", "creds.password", "fourth-secret"),
					resource.TestCheckNoResourceAttr("restapi_object.Foo", "api_data.creds"),
					checkNotInState("fourth-secret"),
				),
			},
			{
				// update_data is the update payload, so data_wo is merged into it.
				// The server now differs from data, which restapi reports as drift with or without data_wo.
				Config: dataWOConfig(uri, data, `{"auth":{"password":"third-secret"}}`, 4,
					`update_data = jsonencode({ id = "1234", name = "db-renamed" })`),
				ExpectNonEmptyPlan: true,
				Check: resource.ComposeTestCheckFunc(
					checkServerValue(objects, "1234", "name", "db-renamed"),
					checkServerValue(objects, "1234", "auth.password", "third-secret"),
					checkNotInState("third-secret"),
				),
			},
		},
	})
}

// failingServer stores one object, echoes request bodies, and rejects updates while failPut is set.
type failingServer struct {
	mu      sync.Mutex
	obj     map[string]interface{}
	failPut bool
}

func (f *failingServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, _ := io.ReadAll(r.Body)
	switch {
	case r.Method == http.MethodPut && f.failPut:
		w.WriteHeader(http.StatusBadRequest)
	case r.Method == http.MethodPost || r.Method == http.MethodPut:
		_ = json.Unmarshal(b, &f.obj)
	case r.Method == http.MethodDelete:
		f.obj = nil
		return
	default:
		b, _ = json.Marshal(f.obj)
	}
	_, _ = w.Write(b)
}

func (f *failingServer) set(failPut bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failPut = failPut
}

func (f *failingServer) password() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, _ := f.obj["password"].(string)
	return p
}

func TestAccRestApiObject_DataWOFailedUpdate(t *testing.T) {
	f := &failingServer{}
	srv := httptest.NewServer(f)
	defer srv.Close()
	uri := srv.URL
	data := `{"id":"1234","name":"db"}`

	resource.UnitTest(t, resource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		Steps: []resource.TestStep{
			{
				Config: dataWOConfig(uri, data, `{"password":"first-secret"}`, 1, ""),
			},
			{
				// The error quotes the echoed body, with the write-only value masked.
				PreConfig:   func() { f.set(true) },
				Config:      dataWOConfig(uri, data, `{"password":"second-secret"}`, 2, ""),
				ExpectError: regexp.MustCompile(`unexpected response code '400'(.|\n)*\*\*\*`),
			},
			{
				// The failed update kept version 1, so the next apply sends the value again.
				PreConfig: func() { f.set(false) },
				Config:    dataWOConfig(uri, data, `{"password":"second-secret"}`, 2, ""),
				Check: func(_ *terraform.State) error {
					if got := f.password(); got != "second-secret" {
						return fmt.Errorf("server password = %q, want the retried value", got)
					}
					return nil
				},
			},
		},
	})
}
