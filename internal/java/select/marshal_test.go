package javaselect

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestTestIDJSONMapRoundTrip(t *testing.T) {
	in := map[TestID]Deps{
		{Class: "demo.UsesTest", Method: "testA"}: {
			Sources: []string{"src/main/java/demo/Sample.java"},
			Methods: []MethodRef{{Owner: "demo/Sample", Name: "used", Desc: "()V"}},
			MethodFlags: map[string]uint16{
				"demo.Sample.used": 0x0002,
			},
			Digests: map[string]string{"src/main/java/demo/Sample.java": "abc"},
		},
		{Class: "demo.OtherTest", Method: "testB"}: {
			Sources: []string{"src/main/java/demo/Other.java"},
		},
	}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var back map[TestID]Deps
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back, in) {
		t.Fatalf("round trip:\n got %#v\nwant %#v", back, in)
	}

	// A class-wide id has an empty method. The key still contains '#'.
	classOnly := map[TestID]Deps{{Class: "demo.All", Method: ""}: {}}
	b, err = json.Marshal(classOnly)
	if err != nil {
		t.Fatal(err)
	}
	back = nil
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if _, ok := back[TestID{Class: "demo.All"}]; !ok {
		t.Fatalf("class-only id: %#v", back)
	}
}
