/*
 * Copyright (C) 2026 Franklin D. Amador
 *
 * This software is dual-licensed under the terms of the GPL v2.0 and
 * a commercial license. You may choose to use this software under either
 * license.
 *
 * See the LICENSE files in the project root for full license text.
 */

package wasm

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/apiarytech/beedance/embedded/harden"
)

func TestImageOp(t *testing.T) {
	src := `PROGRAM TEST_Nothing
VAR_OUTPUT failures : INT; message : STRING; done : BOOL; END_VAR
done := TRUE;
END_PROGRAM
PROGRAM Lamp
VAR button AT %IX0.0 : BOOL; lamp AT %QX0.0 : BOOL; scans : DINT; END_VAR
lamp := button;
scans := scans + 1;
END_PROGRAM
PROGRAM OnlyIO
VAR a AT %IX0.0 : BOOL; b AT %QX0.0 : BOOL; END_VAR
b := a;
END_PROGRAM`
	var rep imageReply
	if err := json.Unmarshal(New().Handle([]byte(`{"op":"image","source":`+jsonString(src)+`}`)), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Program != "Lamp" || rep.Size < 12 || len(rep.SHA256) != 64 {
		t.Fatalf("%+v", rep)
	}
	data, err := base64.StdEncoding.DecodeString(rep.Image)
	if err != nil || len(data) != rep.Size {
		t.Fatalf("image %d bytes, %v", len(data), err)
	}
	im, err := harden.DecodeImage(data)
	if err != nil {
		t.Fatal(err)
	}
	if im.Checksum() != rep.Checksum {
		t.Fatalf("checksum %d, decoded %d", rep.Checksum, im.Checksum())
	}
	var e errorReply
	json.Unmarshal(New().Handle([]byte(`{"op":"image","source":`+jsonString(src)+`,"program":"Nope"}`)), &e)
	if !strings.Contains(e.Error, "Nope") {
		t.Fatalf("error %q", e.Error)
	}
	// Located variables alone: an image all the same.
	var only imageReply
	json.Unmarshal(New().Handle([]byte(`{"op":"image","source":`+jsonString(src)+`,"program":"OnlyIO"}`)), &only)
	if only.Program != "OnlyIO" || only.Image == "" {
		t.Fatalf("OnlyIO: %+v", only)
	}
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
