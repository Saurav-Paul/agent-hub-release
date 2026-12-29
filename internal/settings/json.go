package settings

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// object is a JSON object that keeps its keys in order, so rewriting an
// agent's settings file changes only the parts agent-hub owns.
type object struct {
	kvs []kv
}

type kv struct {
	key string
	val json.RawMessage
}

func (o *object) parse(b []byte) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	t, err := dec.Token()
	if err != nil {
		return err
	}
	if d, ok := t.(json.Delim); !ok || d != '{' {
		return fmt.Errorf("want a JSON object")
	}
	o.kvs = nil
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return err
		}
		key, _ := t.(string)
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return err
		}
		o.kvs = append(o.kvs, kv{key, raw})
	}
	_, err = dec.Token()
	return err
}

func (o *object) keys() []string {
	out := make([]string, len(o.kvs))
	for i, x := range o.kvs {
		out[i] = x.key
	}
	return out
}

func (o *object) get(key string) (json.RawMessage, bool) {
	for _, x := range o.kvs {
		if x.key == key {
			return x.val, true
		}
	}
	return nil, false
}

func (o *object) set(key string, val json.RawMessage) {
	for i, x := range o.kvs {
		if x.key == key {
			o.kvs[i].val = val
			return
		}
	}
	o.kvs = append(o.kvs, kv{key, val})
}

func (o *object) del(key string) {
	for i, x := range o.kvs {
		if x.key == key {
			o.kvs = append(o.kvs[:i], o.kvs[i+1:]...)
			return
		}
	}
}

func (o *object) bytes() json.RawMessage {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, x := range o.kvs {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(x.key)
		b.Write(k)
		b.WriteByte(':')
		b.Write(x.val)
	}
	b.WriteByte('}')
	return b.Bytes()
}

// indent is the object as a settings file: two-space indent, final newline.
func (o *object) indent() []byte {
	var b bytes.Buffer
	if err := json.Indent(&b, o.bytes(), "", "  "); err != nil {
		return o.bytes()
	}
	b.WriteByte('\n')
	return b.Bytes()
}

// mustJSON marshals without HTML escaping, as the agents write their files.
func mustJSON(v any) json.RawMessage {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		panic(err)
	}
	return bytes.TrimRight(b.Bytes(), "\n")
}
