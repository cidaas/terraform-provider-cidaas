package app

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestUniqueProviderIDsValidator(t *testing.T) {
	ctx := context.Background()
	elemTypes := map[string]attr.Type{
		"provider_id":         types.StringType,
		"is_provider_visible": types.BoolType,
	}
	objType := types.ObjectType{AttrTypes: elemTypes}

	entry := func(id types.String, visible types.Bool) attr.Value {
		return types.ObjectValueMust(elemTypes, map[string]attr.Value{
			"provider_id":         id,
			"is_provider_visible": visible,
		})
	}

	tests := []struct {
		name    string
		elems   []attr.Value
		wantErr bool
	}{
		{
			name: "multiple unknown provider_ids allowed at plan time",
			elems: []attr.Value{
				entry(types.StringUnknown(), types.BoolNull()),
				entry(types.StringUnknown(), types.BoolNull()),
			},
			wantErr: false,
		},
		{
			name: "mixed known and unknown provider_ids allowed",
			elems: []attr.Value{
				entry(types.StringValue("google"), types.BoolValue(true)),
				entry(types.StringUnknown(), types.BoolNull()),
				entry(types.StringUnknown(), types.BoolValue(false)),
			},
			wantErr: false,
		},
		{
			name: "distinct known provider_ids allowed",
			elems: []attr.Value{
				entry(types.StringValue("google"), types.BoolValue(true)),
				entry(types.StringValue("apple"), types.BoolValue(true)),
			},
			wantErr: false,
		},
		{
			name: "duplicate known provider_id rejected even with different visibility",
			elems: []attr.Value{
				entry(types.StringValue("google"), types.BoolValue(true)),
				entry(types.StringValue("google"), types.BoolValue(false)),
			},
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			list := types.ListValueMust(objType, tc.elems)
			var resp validator.ListResponse
			uniqueProviderIDsValidator{}.ValidateList(ctx, validator.ListRequest{
				Path:        path.Root("identity_providers").AtName("providers"),
				ConfigValue: list,
			}, &resp)
			if tc.wantErr && !resp.Diagnostics.HasError() {
				t.Fatalf("expected error, got none")
			}
			if !tc.wantErr && resp.Diagnostics.HasError() {
				t.Fatalf("unexpected error: %v", resp.Diagnostics)
			}
		})
	}
}
