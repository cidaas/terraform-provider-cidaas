package client

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"strings"
)

// appServerOwnedKeys are appv3 fields tagged api:"ro". app-srv keeps them from the stored app
// whatever the body says (apikit ROmode ignore), so they are dropped from the update body. This
// also keeps client_secrets returned by GET out of the request.
var appServerOwnedKeys = []string{
	"_id", "client_id_issued_at", "created_time", "updated_time",
	"client_secrets", "signing_key_config", "registration", "nhi",
}

// mergeAppConfiguration builds the PUT body for an update from the app as stored on app-srv
// (current, raw JSON object) and the fields the provider manages (desired).
//
// PUT /app-srv/apps/{id} is a full replace (apikit.ApplyReplace): writable fields absent from
// the body are reset. Sending only AppConfigurationModel would wipe every appv3 field the
// provider does not model (net_id, oidc_client_metadata, par_config, ...), so the managed
// fields are overlaid onto the stored document instead:
//   - a managed field present in desired replaces the stored value; nested objects are merged
//     recursively so unmodeled sub-fields survive;
//   - a managed field absent from desired (empty, omitempty) is removed (for an object: its
//     modeled sub-fields; unmodeled ones such as identity_providers.net_id stay), keeping the reset
//     semantics for attributes the configuration no longer sets, unless it is tagged
//     merge:"keep" (then the stored value is kept);
//   - map fields (application_meta_data) keep stored entries whose value is not a string,
//     because Terraform only models string values;
//   - every other stored field is sent back unchanged.
func mergeAppConfiguration(current map[string]any, desired AppConfigurationModel) (map[string]any, error) {
	raw, err := json.Marshal(desired)
	if err != nil {
		return nil, fmt.Errorf("encode app configuration: %w", err)
	}
	desiredMap, err := decodeJSONObject(raw)
	if err != nil {
		return nil, fmt.Errorf("decode app configuration: %w", err)
	}
	out := make(map[string]any, len(current)+len(desiredMap))
	maps.Copy(out, current)
	keep := make(map[string]bool, len(desired.KeepStored))
	for _, k := range desired.KeepStored {
		keep[k] = true
	}
	mergeManagedFields(out, desiredMap, reflect.TypeOf(desired), "", keep)
	for _, k := range appServerOwnedKeys {
		delete(out, k)
	}
	return out, nil
}

// mergeManagedFields overlays desired onto dst for every JSON field declared on t. prefix is the
// JSON path of dst; fields listed in keep and absent from desired keep their stored value.
func mergeManagedFields(dst, desired map[string]any, t reflect.Type, prefix string, keep map[string]bool) {
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		name := jsonFieldName(f)
		if name == "" || f.Tag.Get("merge") == "-" {
			continue
		}
		ft := f.Type
		for ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		want, wantOK := desired[name]
		fieldPath := prefix + name
		if !wantOK && (f.Tag.Get("merge") == "keep" || keep[fieldPath]) {
			// merge:"keep": an unset value keeps the stored one instead of resetting it.
			continue
		}

		switch {
		case ft.Kind() == reflect.Map:
			merged := map[string]any{}
			if stored, ok := dst[name].(map[string]any); ok {
				for k, v := range stored {
					if _, isString := v.(string); !isString {
						merged[k] = v
					}
				}
			}
			if wantMap, ok := want.(map[string]any); ok {
				maps.Copy(merged, wantMap)
			}
			if len(merged) == 0 {
				delete(dst, name)
			} else {
				dst[name] = merged
			}
		case !wantOK && ft.Kind() == reflect.Struct:
			// A managed object the provider doesn't send: remove its modeled sub-fields but keep
			// the ones it doesn't model (e.g. identity_providers.net_id set in the Admin UI).
			stored, ok := dst[name].(map[string]any)
			if !ok {
				delete(dst, name)
				continue
			}
			nested := maps.Clone(stored)
			mergeManagedFields(nested, map[string]any{}, ft, fieldPath+".", keep)
			if len(nested) == 0 {
				delete(dst, name)
			} else {
				dst[name] = nested
			}
		case !wantOK:
			delete(dst, name)
		case ft.Kind() == reflect.Struct:
			stored, storedOK := dst[name].(map[string]any)
			wantMap, wantIsMap := want.(map[string]any)
			if !storedOK || !wantIsMap {
				dst[name] = want
				continue
			}
			nested := maps.Clone(stored)
			mergeManagedFields(nested, wantMap, ft, fieldPath+".", keep)
			dst[name] = nested
		default:
			dst[name] = want
		}
	}
}

// jsonFieldName returns the JSON key of f, or "" when f is not serialized.
func jsonFieldName(f reflect.StructField) string {
	if !f.IsExported() {
		return ""
	}
	tag := f.Tag.Get("json")
	if tag == "-" {
		return ""
	}
	name, _, _ := strings.Cut(tag, ",")
	if name == "" {
		return f.Name
	}
	return name
}

// decodeJSONObject decodes a JSON object keeping numbers as json.Number, so integers in
// fields the provider does not model round-trip without float rounding.
func decodeJSONObject(raw []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var out map[string]any
	if err := dec.Decode(&out); err != nil {
		return nil, err
	}
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}
