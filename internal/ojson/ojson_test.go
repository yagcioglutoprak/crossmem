package ojson

import "testing"

func TestRoundTripKeepsOrderAndText(t *testing.T) {
	in := `{
  "zeta": 1,
  "alpha": {
    "command": "a && b > /dev/null <in",
    "timeout": 10.50,
    "list": [
      true,
      null,
      []
    ],
    "empty": {}
  }
}
`
	v, err := Parse([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	out, err := Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != in {
		t.Errorf("got:\n%s\nwant:\n%s", out, in)
	}
}

func TestSetAndDelete(t *testing.T) {
	v, _ := Parse([]byte(`{"b": 1, "a": 2}`))
	obj := v.(*Object)
	obj.Set("a", 3)
	obj.Set("c", 4)
	obj.Delete("b")
	out, _ := Marshal(obj)
	if want := "{\n  \"a\": 3,\n  \"c\": 4\n}\n"; string(out) != want {
		t.Errorf("got %s, want %s", out, want)
	}
}

func TestParseRejectsTrailingData(t *testing.T) {
	if _, err := Parse([]byte(`{} {}`)); err == nil {
		t.Error("want an error")
	}
}
