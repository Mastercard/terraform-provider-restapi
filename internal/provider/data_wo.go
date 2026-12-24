package provider

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/Mastercard/terraform-provider-restapi/internal/apiclient"
	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-log/tflog"
)

// dataWOKeysPrivateKey holds the keys of data_wo, never its values, so Read can strip them from responses.
const dataWOKeysPrivateKey = "data_wo_keys"

type privateState interface {
	GetKey(ctx context.Context, key string) ([]byte, diag.Diagnostics)
	SetKey(ctx context.Context, key string, value []byte) diag.Diagnostics
}

// setDataWO passes data_wo from the configuration to obj, and masks its string values in logs.
func setDataWO(ctx context.Context, config tfsdk.Config, obj *apiclient.APIObject, diags *diag.Diagnostics) (context.Context, []string) {
	var dataWO jsontypes.Normalized
	diags.Append(config.GetAttribute(ctx, path.Root("data_wo"), &dataWO)...)
	if diags.HasError() || dataWO.IsNull() || dataWO.IsUnknown() {
		return ctx, nil
	}
	if err := obj.SetDataWO(dataWO.ValueString()); err != nil {
		diags.AddError("Invalid data_wo", err.Error())
		return ctx, nil
	}

	var v interface{}
	_ = json.Unmarshal([]byte(dataWO.ValueString()), &v)
	secrets := stringLeaves(v, nil)
	ctx = tflog.MaskAllFieldValuesStrings(ctx, secrets...)
	ctx = tflog.MaskMessageStrings(ctx, secrets...)
	return ctx, secrets
}

func setDataWOKeys(ctx context.Context, private privateState, obj *apiclient.APIObject) diag.Diagnostics {
	keys := obj.GetDataWOKeys()
	if keys == nil {
		return private.SetKey(ctx, dataWOKeysPrivateKey, nil)
	}
	b, err := json.Marshal(keys)
	if err != nil {
		var diags diag.Diagnostics
		diags.AddError("Error Storing data_wo Keys", err.Error())
		return diags
	}
	return private.SetKey(ctx, dataWOKeysPrivateKey, b)
}

func getDataWOKeys(ctx context.Context, private privateState, obj *apiclient.APIObject) diag.Diagnostics {
	b, diags := private.GetKey(ctx, dataWOKeysPrivateKey)
	if diags.HasError() || len(b) == 0 {
		return diags
	}
	var keys map[string]interface{}
	if err := json.Unmarshal(b, &keys); err != nil {
		diags.AddError("Error Reading data_wo Keys", err.Error())
		return diags
	}
	obj.SetDataWOKeys(keys)
	return diags
}

// stringLeaves collects the non-empty string values of a decoded JSON document.
func stringLeaves(v interface{}, out []string) []string {
	switch t := v.(type) {
	case map[string]interface{}:
		for _, e := range t {
			out = stringLeaves(e, out)
		}
	case []interface{}:
		for _, e := range t {
			out = stringLeaves(e, out)
		}
	case string:
		if t != "" {
			out = append(out, t)
		}
	}
	return out
}

// redact replaces the write-only values in s, for errors that may quote a request or response.
func redact(s string, secrets []string) string {
	for _, v := range secrets {
		s = strings.ReplaceAll(s, v, "***")
	}
	return s
}
