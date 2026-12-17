package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// outline writes a JSON document's shape, for reading undocumented formats: keys in order, types,
// array sizes and sample values, down to maxDepth.
func outline(w io.Writer, data []byte, maxDepth int) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	n, err := readNode(d)
	if err != nil {
		return fmt.Errorf("outline: %w", err)
	}
	var b strings.Builder
	n.write(&b, "$", 0, maxDepth)
	_, err = io.WriteString(w, b.String())
	return err
}

// A node is one value of the document. Read token by token, since a map would lose the key order.
type node struct {
	// kind is '{', '[' or 0 for anything else.
	kind json.Delim
	// keys and values are an object's, in order; for an array, values holds only its first element.
	keys   []string
	values []*node
	// count is an array's length.
	count int
	// sample is a leaf's type and value.
	sample string
}

func readNode(d *json.Decoder) (*node, error) {
	tok, err := d.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		n := &node{kind: t}
		for d.More() {
			if t == '{' {
				key, err := d.Token()
				if err != nil {
					return nil, err
				}
				n.keys = append(n.keys, key.(string)) // keys are strings
			}
			v, err := readNode(d)
			if err != nil {
				return nil, err
			}
			if t == '{' || n.count == 0 {
				n.values = append(n.values, v)
			}
			n.count++
		}
		if _, err := d.Token(); err != nil { // the closing delimiter
			return nil, err
		}
		return n, nil
	case string:
		return &node{sample: `string  "` + sample(t) + `"`}, nil
	case json.Number:
		return &node{sample: "number  " + sample(t.String())}, nil
	case bool:
		return &node{sample: fmt.Sprintf("bool    %t", t)}, nil
	case nil:
		return &node{sample: "null"}, nil
	}
	return nil, errors.New("unexpected token")
}

func (n *node) write(b *strings.Builder, name string, depth, maxDepth int) {
	indent := strings.Repeat("  ", depth)
	switch n.kind {
	case '{':
		fmt.Fprintf(b, "%s%s  {%d keys}\n", indent, name, len(n.keys))
		if depth >= maxDepth {
			fmt.Fprintf(b, "%s  …\n", indent)
			return
		}
		for i, key := range n.keys {
			n.values[i].write(b, key, depth+1, maxDepth)
		}
	case '[':
		fmt.Fprintf(b, "%s%s  [%d]\n", indent, name, n.count)
		if n.count == 0 || depth >= maxDepth {
			return
		}
		n.values[0].write(b, "[0]", depth+1, maxDepth)
		if n.count > 1 {
			fmt.Fprintf(b, "%s  … %d more\n", indent, n.count-1)
		}
	default:
		fmt.Fprintf(b, "%s%s  %s\n", indent, name, n.sample)
	}
}

// sample shortens a value to what fits on an outline's line.
func sample(s string) string { return truncate(s, 60) }

// saveJSON writes data, indented, to name in dir and returns its path.
func saveJSON(dir, name string, data []byte) (string, error) {
	var b bytes.Buffer
	if err := json.Indent(&b, data, "", "  "); err != nil {
		return "", fmt.Errorf("%s: %w", name, err)
	}
	b.WriteByte('\n')
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		return "", err
	}
	return path, nil
}
