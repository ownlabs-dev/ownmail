package jmap

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/emersion/go-vcard"
)

func decodeVCard(t *testing.T, s string) vcard.Card {
	t.Helper()
	card, err := vcard.NewDecoder(strings.NewReader(strings.ReplaceAll(s, "\n", "\r\n"))).Decode()
	if err != nil {
		t.Fatal(err)
	}
	return card
}

const sampleVCard = `BEGIN:VCARD
VERSION:3.0
UID:zed-1
FN:Dr. Zed Müller
N:Müller;Zed;Anton;Dr.;
NICKNAME:Zeddy
ORG:Beispiel GmbH;Einkauf
TITLE:Leiter
EMAIL;TYPE=work,pref:zed@beispiel.test
EMAIL;TYPE=home:zed@home.test
TEL;TYPE=cell:+49 170 555
TEL;TYPE=work,voice:+49 30 1234
ADR;TYPE=work:;;Hauptstr. 1;Berlin;;10115;Deutschland
BDAY:1980-02-29
NOTE:Mag Kaffee
URL:https://zed.example
PHOTO;ENCODING=b;TYPE=JPEG:AAAA
X-OTHER-PROGRAM:keep me
END:VCARD
`

func TestCardToJSContact(t *testing.T) {
	js := cardToJS(decodeVCard(t, sampleVCard))
	b, _ := json.Marshal(js)
	s := string(b)
	for _, want := range []string{`"uid":"zed-1"`, `"kind":"individual"`, `"full":"Dr. Zed Müller"`, `{"kind":"given","value":"Zed"}`,
		`{"kind":"surname","value":"Müller"}`, `{"kind":"title","value":"Dr."}`, `"n1":{"name":"Zeddy"}`,
		`"o1":{"name":"Beispiel GmbH","units":[{"name":"Einkauf"}]}`, `"t1":{"kind":"title","name":"Leiter"}`,
		`"e1":{"address":"zed@beispiel.test","contexts":{"work":true},"pref":1}`, `"e2":{"address":"zed@home.test","contexts":{"private":true}}`,
		`"features":{"mobile":true}`, `{"kind":"locality","value":"Berlin"}`, `{"kind":"postcode","value":"10115"}`,
		`"birth":{"date":{"@type":"PartialDate","day":29,"month":2,"year":1980},"kind":"birth"}`, `"note":"Mag Kaffee"`,
		`"uri":"https://zed.example"`} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %s in %s", want, s)
		}
	}
}

func TestJSContactToCardKeepsOtherLines(t *testing.T) {
	card := decodeVCard(t, sampleVCard)
	js := cardToJS(card)
	// A program changes the name and the work address, drops the home one.
	patch := map[string]json.RawMessage{
		"name/full":         json.RawMessage(`"Zed Mueller"`),
		"emails/e2":         json.RawMessage(`null`),
		"emails/e1/address": json.RawMessage(`"z.mueller@beispiel.test"`),
		"phones/p3":         json.RawMessage(`{"number":"+49 40 9999","features":{"fax":true},"contexts":{"work":true}}`),
	}
	if bad := applyPatch(js, patch); bad != "" {
		t.Fatalf("patch %s", bad)
	}
	if msg := jsToCard(js, card); msg != "" {
		t.Fatal(msg)
	}
	var buf bytes.Buffer
	if err := vcard.NewEncoder(&buf).Encode(card); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{"FN:Zed Mueller", "z.mueller@beispiel.test", "X-OTHER-PROGRAM:keep me", "PHOTO", "BDAY:1980-02-29",
		"ORG:Beispiel GmbH;Einkauf", "+49 40 9999", "fax"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "zed@home.test") {
		t.Errorf("removed address still there:\n%s", out)
	}
	// Read back: the same card.
	again := cardToJS(decodeVCard(t, strings.ReplaceAll(out, "\r\n", "\n")))
	if obj(obj(again["name"]))["full"] != "Zed Mueller" || len(obj(again["emails"])) != 1 || len(obj(again["phones"])) != 3 {
		t.Fatalf("read back %v", again)
	}
}

func TestJSContactRefusesWhatItCantStore(t *testing.T) {
	for js, want := range map[string]string{
		`{"media":{"m":{"uri":"x"}}}`:                                                         "media",
		`{"emails":{"e":{"address":"not an address"}}}`:                                       "emails/e/address",
		`{"anniversaries":{"b":{"kind":"birth","date":{"@type":"PartialDate","year":1999}}}}`: "anniversaries/b",
		`{"kind":"robot"}`: "robot",
	} {
		var m map[string]any
		json.Unmarshal([]byte(js), &m)
		if msg := jsToCard(m, vcard.Card{}); !strings.Contains(msg, want) {
			t.Errorf("%s: %q", js, msg)
		}
	}
}

func TestApplyPatch(t *testing.T) {
	m := map[string]any{"a": map[string]any{"b/c": 1.0, "d": 2.0}}
	if bad := applyPatch(m, map[string]json.RawMessage{"a/b~1c": json.RawMessage(`5`), "a/d": json.RawMessage(`null`), "e": json.RawMessage(`"x"`)}); bad != "" {
		t.Fatal(bad)
	}
	if obj(m["a"])["b/c"] != 5.0 || obj(m["a"])["d"] != nil || m["e"] != "x" {
		t.Fatalf("%v", m)
	}
	if bad := applyPatch(m, map[string]json.RawMessage{"missing/x": json.RawMessage(`1`)}); bad != "missing/x" {
		t.Fatalf("bad %q", bad)
	}
}
