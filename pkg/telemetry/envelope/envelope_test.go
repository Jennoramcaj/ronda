package envelope

import (
	"bytes"
	"errors"
	"testing"
)

var testLimits = Limits{MaxItems: 3, MaxItemSize: 16}

func TestParse(t *testing.T) {
	type item struct{ typ, payload string }
	tests := []struct {
		name  string
		input string
		items []item
		err   Kind
	}{
		{
			name:  "item with length",
			input: "{\"event_id\":\"abc\"}\n{\"type\":\"event\",\"length\":7}\n{\"a\":1}\n",
			items: []item{{"event", `{"a":1}`}},
		},
		{
			name:  "length payload may contain newlines",
			input: "{}\n{\"type\":\"attachment\",\"length\":3}\na\nb\n",
			items: []item{{"attachment", "a\nb"}},
		},
		{
			name:  "item without length",
			input: "{}\n{\"type\":\"event\"}\n{\"a\":1}\n",
			items: []item{{"event", `{"a":1}`}},
		},
		{
			name:  "missing final newline",
			input: "{}\n{\"type\":\"event\",\"length\":2}\n{}\n{\"type\":\"session\"}\n{\"b\":2}",
			items: []item{{"event", "{}"}, {"session", `{"b":2}`}},
		},
		{
			name:  "empty payload without length",
			input: "{}\n{\"type\":\"client_report\"}\n\n{\"type\":\"event\"}\n{}\n",
			items: []item{{"client_report", ""}, {"event", "{}"}},
		},
		{
			name:  "empty payload with length zero",
			input: "{}\n{\"type\":\"attachment\",\"length\":0}\n\n",
			items: []item{{"attachment", ""}},
		},
		{
			name:  "header only",
			input: "{\"event_id\":\"abc\"}\n",
		},
		{
			name:  "header without newline",
			input: "{}",
		},
		{name: "empty input", input: "", err: Malformed},
		{name: "envelope header not JSON", input: "hello\n", err: Malformed},
		{name: "envelope header null", input: "null\n", err: Malformed},
		{name: "item header not JSON", input: "{}\nnope\n{}\n", err: Malformed},
		{name: "item header without type", input: "{}\n{\"length\":2}\n{}\n", err: Malformed},
		{name: "length beyond body", input: "{}\n{\"type\":\"event\",\"length\":10}\n{}\n", err: Malformed},
		{name: "negative length", input: "{}\n{\"type\":\"event\",\"length\":-1}\n", err: Malformed},
		{name: "fractional length", input: "{}\n{\"type\":\"event\",\"length\":1.5}\n{}\n", err: Malformed},
		{name: "no newline after length payload", input: "{}\n{\"type\":\"event\",\"length\":2}\n{}x\n", err: Malformed},
		{name: "length over item limit", input: "{}\n{\"type\":\"event\",\"length\":17}\n", err: ItemTooLarge},
		{
			name:  "line payload over item limit",
			input: "{}\n{\"type\":\"event\"}\n" + string(bytes.Repeat([]byte("x"), 17)) + "\n",
			err:   ItemTooLarge,
		},
		{
			name:  "too many items",
			input: "{}\n{\"type\":\"a\"}\n\n{\"type\":\"b\"}\n\n{\"type\":\"c\"}\n\n{\"type\":\"d\"}\n\n",
			err:   TooManyItems,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env, err := Parse([]byte(tt.input), testLimits)

			if tt.err != 0 {
				var perr *Error
				if !errors.As(err, &perr) || perr.Kind != tt.err {
					t.Fatalf("got error %v, want kind %d", err, tt.err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(env.Items) != len(tt.items) {
				t.Fatalf("got %d items, want %d", len(env.Items), len(tt.items))
			}
			for i, want := range tt.items {
				got := env.Items[i]
				if got.Type != want.typ || string(got.Payload) != want.payload {
					t.Errorf("item %d = %q %q, want %q %q", i, got.Type, got.Payload, want.typ, want.payload)
				}
			}
		})
	}
}

func TestParseReadsEnvelopeHeader(t *testing.T) {
	input := `{"event_id":"9ec79c33ec9942ab8353589fcb2e04dc","sdk":{"name":"sentry.php.laravel","version":"4.10.0"}}` + "\n"

	env, err := Parse([]byte(input), testLimits)
	if err != nil {
		t.Fatal(err)
	}
	if env.Header.EventID != "9ec79c33ec9942ab8353589fcb2e04dc" || env.Header.SDK.Name != "sentry.php.laravel" || env.Header.SDK.Version != "4.10.0" {
		t.Errorf("unexpected header %+v", env.Header)
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte("{\"event_id\":\"abc\"}\n{\"type\":\"event\",\"length\":7}\n{\"a\":1}\n"))
	f.Add([]byte("{}\n{\"type\":\"event\"}\n{}\n{\"type\":\"session\"}\n{}"))
	f.Add([]byte("{}\n{\"type\":\"attachment\",\"length\":0}\n\n"))
	f.Add([]byte("{}\n{\"type\":\"event\",\"length\":99999999999999999999}\n"))

	f.Fuzz(func(t *testing.T, data []byte) {
		env, err := Parse(data, testLimits)
		if err != nil {
			var perr *Error
			if !errors.As(err, &perr) {
				t.Fatalf("untyped error %v", err)
			}
			if perr.Offset < 0 || perr.Offset > len(data) {
				t.Fatalf("offset %d out of range", perr.Offset)
			}
			return
		}
		if len(env.Items) > testLimits.MaxItems {
			t.Fatalf("%d items over limit", len(env.Items))
		}
		for _, it := range env.Items {
			if it.Type == "" || len(it.Payload) > testLimits.MaxItemSize {
				t.Fatalf("invalid item %+v", it)
			}
		}
	})
}
