package validate

import "testing"

// The str() and type name Python gives each JSON value, as checked with
// python3 -c 'import json; v = json.loads(...); print(str(v), type(v).__name__)'.
func TestPyJSON(t *testing.T) {
	for _, tt := range []struct {
		in, str, typ string
		truthy       bool
	}{
		{`-0`, "0", "int", false},
		{`123456789012345678901234567890`, "123456789012345678901234567890", "int", true},
		{`1.0`, "1.0", "float", true},
		{`1e20`, "1e+20", "float", true},
		{`1E-7`, "1e-07", "float", true},
		{`-0.0`, "-0.0", "float", false},
		{`1e400`, "inf", "float", true},
		{`NaN`, "nan", "float", true},
		{`-Infinity`, "-inf", "float", true},
		{` "aé😀" `, "aé😀", "str", true},
		{`""`, "", "str", false},
		{`null`, "None", "NoneType", false},
		{`true`, "True", "bool", true},
		{`[]`, "[]", "list", false},
		{`[1, "a'b", "c\"d", null, false]`, `[1, "a'b", 'c"d', None, False]`, "list", true},
		{`{"b": 1, "a": {"x": [2.5]}, "b": 3}`, "{'b': 3, 'a': {'x': [2.5]}}", "dict", true},
		{`{}`, "{}", "dict", false},
	} {
		v, err := pyJSONLoads(tt.in)
		if err != nil {
			t.Errorf("%s: %v", tt.in, err)
			continue
		}
		if s := pyValueStr(v); s != tt.str {
			t.Errorf("%s: str %q, want %q", tt.in, s, tt.str)
		}
		if n := pyTypeName(v); n != tt.typ {
			t.Errorf("%s: type %s, want %s", tt.in, n, tt.typ)
		}
		if b := pyTruthy(v); b != tt.truthy {
			t.Errorf("%s: truthy %v", tt.in, b)
		}
	}
	for _, bad := range []string{``, `{bad`, `{"a": 1} x`, `01`, `1.`, `[1,]`, `{"a":1,}`, "\"a\tb\"", `'a'`, `{1: 2}`, `nul`} {
		if _, err := pyJSONLoads(bad); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
	if got := pyPrefix("ééé", 2); got != "éé" {
		t.Errorf("pyPrefix %q", got)
	}
}
