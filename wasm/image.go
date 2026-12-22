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
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"

	"github.com/apiarytech/beedance/compiler"
	"github.com/apiarytech/beedance/embedded/harden"
	"github.com/apiarytech/beedance/object"
)

// imageReply is the image op's reply: a PROGRAM as a program image
// (harden.EncodeImage), what a PLC takes as a new program while it runs.
type imageReply struct {
	Program string `json:"program"`
	// Image is the encoded image, base64; Size its length in bytes.
	Image string `json:"image"`
	Size  int    `json:"size"`
	// Checksum is the image's checksum (harden.Image.Checksum), which a
	// controller reports for the program it runs; SHA256 is the hex digest
	// of the encoded bytes, for a host that signs what it sends.
	Checksum uint32 `json:"checksum"`
	SHA256   string `json:"sha256"`
}

// imageOp builds the program image of req.Program (or the source's first
// PROGRAM that is not a test).
func imageOp(req Request) (imageReply, error) {
	object.FinalizeBuiltins()
	program, err := parse(req.Source)
	if err != nil {
		return imageReply{}, err
	}
	decl, err := pick(program, req.Program)
	if err != nil {
		return imageReply{}, err
	}
	compiled, err := compiler.NewCompilerWithBuiltins(object.Builtins).CompileProgramUnit(program, decl.Name.Value)
	if err != nil {
		return imageReply{}, fmt.Errorf("compile: %w", err)
	}
	im := harden.ImageOf(compiled)
	if im.Globals == 0 {
		return imageReply{}, fmt.Errorf("%s declares only located (AT) variables: a program image needs a variable of its own", decl.Name.Value)
	}
	data, err := harden.EncodeImage(im)
	if err != nil {
		return imageReply{}, err
	}
	sum := sha256.Sum256(data)
	return imageReply{Program: decl.Name.Value, Image: base64.StdEncoding.EncodeToString(data), Size: len(data),
		Checksum: im.Checksum(), SHA256: hex.EncodeToString(sum[:])}, nil
}
