package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/Boom-Vitt/obserp/internal/backupcrypto"
)

func main() {
	var request struct {
		Action, Passphrase string
		Data               []byte
	}
	if err := json.NewDecoder(io.LimitReader(os.Stdin, 1024*1024)).Decode(&request); err != nil {
		fail()
	}
	var output bytes.Buffer
	var err error
	switch request.Action {
	case "encrypt":
		err = backupcrypto.Encrypt(&output, bytes.NewReader(request.Data), request.Passphrase)
	case "decrypt":
		err = backupcrypto.Decrypt(&output, bytes.NewReader(request.Data), request.Passphrase)
	default:
		fail()
	}
	if err != nil {
		fail()
	}
	if json.NewEncoder(os.Stdout).Encode(output.Bytes()) != nil {
		fail()
	}
}
func fail() {
	_, _ = fmt.Fprintln(os.Stderr, "synthetic backup interoperability check failed")
	os.Exit(1)
}
