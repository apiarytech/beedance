/*
 * Copyright (C) 2026 Franklin D. Amador
 *
 * This software is dual-licensed under the terms of the GPL v2.0 and
 * a commercial license. You may choose to use this software under either
 * license.
 *
 * See the LICENSE files in the project root for full license text.
 */

package rig

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// parseTraceRequest reads trace's request from its line as package json
// would into a traceRequest (its field names in any case, other fields
// skipped), its set into inputs, a list, not Set, without package json:
// on a classic ESP32 what package json keeps for the request's types, and
// a map for each scan with inputs, are a tenth of the heap or more, and a
// lesson's long trace then does not fit.
func parseTraceRequest(line []byte) (traceRequest, error) {
	var req traceRequest
	p := &jsonReader{b: line}
	err := p.object(func(key string) error {
		switch {
		case strings.EqualFold(key, "scans"):
			return p.integer(&req.Scans)
		case strings.EqualFold(key, "from"):
			return p.integer(&req.From)
		case strings.EqualFold(key, "interval_us"):
			return p.integer(&req.IntervalUs)
		case strings.EqualFold(key, "staged"):
			v, err := p.value()
			req.Staged = v == true
			return err
		case strings.EqualFold(key, "slots"):
			if p.null() {
				return nil
			}
			req.Slots = []int{} // [] is empty, not nil, as package json has it
			return p.array(func() error {
				var n int
				err := p.integer(&n)
				req.Slots = append(req.Slots, n)
				return err
			})
		case strings.EqualFold(key, "addresses"):
			if p.null() {
				return nil
			}
			req.Addresses = []string{}
			return p.array(func() error {
				s, err := p.str()
				req.Addresses = append(req.Addresses, s)
				return err
			})
		case strings.EqualFold(key, "set"):
			if p.null() {
				return nil
			}
			req.inputs = []traceInput{}
			return p.object(func(scan string) error {
				n, err := strconv.Atoi(scan)
				if err != nil {
					return fmt.Errorf("set: %q is not a scan", scan)
				}
				return p.object(func(addr string) error {
					v, err := p.value()
					// A later one of the same scan and address wins, as in
					// a map.
					for i := range req.inputs {
						if req.inputs[i].scan == n && req.inputs[i].addr == addr {
							req.inputs[i].value = v
							return err
						}
					}
					req.inputs = append(req.inputs, traceInput{n, addr, v})
					return err
				})
			})
		}
		return p.skip()
	})
	if err == nil {
		p.space()
		if p.i != len(p.b) {
			err = p.fail("after the request")
		}
	}
	return req, err
}

// jsonReader reads JSON text, a value at a time.
type jsonReader struct {
	b []byte
	i int
}

// errJSON is a request that is not JSON, or not the request's shape.
var errJSON = errors.New("rig: the request is not JSON of its shape")

func (p *jsonReader) fail(where string) error {
	return fmt.Errorf("%w: at byte %d, %s", errJSON, p.i, where)
}

func (p *jsonReader) space() {
	for p.i < len(p.b) && (p.b[p.i] == ' ' || p.b[p.i] == '\t' || p.b[p.i] == '\n' || p.b[p.i] == '\r') {
		p.i++
	}
}

// peek is the next byte after space, or 0 at the end.
func (p *jsonReader) peek() byte {
	p.space()
	if p.i < len(p.b) {
		return p.b[p.i]
	}
	return 0
}

func (p *jsonReader) lit(word string) bool {
	p.space()
	if strings.HasPrefix(string(p.b[p.i:min(len(p.b), p.i+len(word))]), word) {
		p.i += len(word)
		return true
	}
	return false
}

// null reads null, if that is what comes.
func (p *jsonReader) null() bool { return p.peek() == 'n' && p.lit("null") }

// object reads an object, calling field for each key with the reader at
// its value; null is an object with no keys.
func (p *jsonReader) object(field func(key string) error) error {
	if p.null() {
		return nil
	}
	if p.peek() != '{' {
		return p.fail("not an object")
	}
	p.i++
	if p.peek() == '}' {
		p.i++
		return nil
	}
	for {
		key, err := p.str()
		if err != nil {
			return err
		}
		if p.peek() != ':' {
			return p.fail("no colon")
		}
		p.i++
		if err := field(key); err != nil {
			return err
		}
		switch p.peek() {
		case ',':
			p.i++
		case '}':
			p.i++
			return nil
		default:
			return p.fail("not a comma or the object's end")
		}
	}
}

// array reads an array, calling elem with the reader at each element;
// null is an empty array.
func (p *jsonReader) array(elem func() error) error {
	if p.null() {
		return nil
	}
	if p.peek() != '[' {
		return p.fail("not an array")
	}
	p.i++
	if p.peek() == ']' {
		p.i++
		return nil
	}
	for {
		if err := elem(); err != nil {
			return err
		}
		switch p.peek() {
		case ',':
			p.i++
		case ']':
			p.i++
			return nil
		default:
			return p.fail("not a comma or the array's end")
		}
	}
}

// number reads a number's text.
func (p *jsonReader) number() (string, error) {
	p.space()
	start := p.i
	for p.i < len(p.b) && strings.IndexByte("+-0123456789.eE", p.b[p.i]) >= 0 {
		p.i++
	}
	if p.i == start {
		return "", p.fail("not a number")
	}
	return string(p.b[start:p.i]), nil
}

// integer reads a number into n, as package json does into an int: a
// fraction or an exponent is not an int.
func (p *jsonReader) integer(n *int) error {
	if p.null() {
		return nil
	}
	text, err := p.number()
	if err != nil {
		return err
	}
	v, err := strconv.ParseInt(text, 10, 0)
	if err != nil {
		return fmt.Errorf("%w: %s is not an int", errJSON, text)
	}
	*n = int(v)
	return nil
}

// str reads a string, its escapes undone.
func (p *jsonReader) str() (string, error) {
	if p.peek() != '"' {
		return "", p.fail("not a string")
	}
	p.i++
	var out []byte
	for p.i < len(p.b) {
		c := p.b[p.i]
		switch {
		case c == '"':
			p.i++
			return string(out), nil
		case c == '\\':
			if p.i+1 >= len(p.b) {
				return "", p.fail("an escape cut off")
			}
			e := p.b[p.i+1]
			p.i += 2
			switch e {
			case '"', '\\', '/':
				out = append(out, e)
			case 'b':
				out = append(out, '\b')
			case 'f':
				out = append(out, '\f')
			case 'n':
				out = append(out, '\n')
			case 'r':
				out = append(out, '\r')
			case 't':
				out = append(out, '\t')
			case 'u':
				r, ok := p.hex4()
				if !ok {
					return "", p.fail("a bad \\u escape")
				}
				if utf16.IsSurrogate(r) {
					r2 := utf8.RuneError
					if p.i+1 < len(p.b) && p.b[p.i] == '\\' && p.b[p.i+1] == 'u' {
						save := p.i
						p.i += 2
						if lo, ok := p.hex4(); ok {
							r2 = lo
						} else {
							p.i = save
						}
					}
					r = utf16.DecodeRune(r, r2)
				}
				out = utf8.AppendRune(out, r)
			default:
				return "", p.fail("an unknown escape")
			}
		case c < 0x20:
			return "", p.fail("a control character in a string")
		default:
			out = append(out, c)
			p.i++
		}
	}
	return "", p.fail("a string not ended")
}

func (p *jsonReader) hex4() (rune, bool) {
	if p.i+4 > len(p.b) {
		return 0, false
	}
	v, err := strconv.ParseUint(string(p.b[p.i:p.i+4]), 16, 32)
	if err != nil {
		return 0, false
	}
	p.i += 4
	return rune(v), true
}

// value reads an input's value as package json does into an any: a bool,
// a float64, a string or nil; an array or an object is read past and
// given as a value no input takes.
func (p *jsonReader) value() (any, error) {
	switch c := p.peek(); {
	case c == 't' && p.lit("true"):
		return true, nil
	case c == 'f' && p.lit("false"):
		return false, nil
	case c == 'n' && p.lit("null"):
		return nil, nil
	case c == '"':
		return p.str()
	case c == '{' || c == '[':
		return struct{}{}, p.skip()
	}
	text, err := p.number()
	if err != nil {
		return nil, err
	}
	f, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return nil, fmt.Errorf("%w: %s is not a number", errJSON, text)
	}
	return f, nil
}

// skip reads past a value of any kind.
func (p *jsonReader) skip() error {
	switch c := p.peek(); {
	case c == '{':
		return p.object(func(string) error { return p.skip() })
	case c == '[':
		return p.array(p.skip)
	case c == '"':
		// Skipped strings are the long ones (the image): no copy.
		p.i++
		for p.i < len(p.b) {
			switch p.b[p.i] {
			case '\\':
				p.i += 2
				continue
			case '"':
				p.i++
				return nil
			}
			p.i++
		}
		return p.fail("a string not ended")
	case c == 't' && p.lit("true"), c == 'f' && p.lit("false"), c == 'n' && p.lit("null"):
		return nil
	}
	_, err := p.number()
	return err
}
