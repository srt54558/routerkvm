// Host-side provisioning tool. Reads an existing generated password over stdin.
// Prints only a bcrypt verifier; never pass a password as a command argument.
package main

import (
	"fmt"
	"golang.org/x/crypto/bcrypt"
	"io"
	"os"
	"strings"
)

func main() {
	b, e := io.ReadAll(io.LimitReader(os.Stdin, 75))
	if e != nil {
		fmt.Fprintln(os.Stderr, "cannot read password")
		os.Exit(1)
	}
	p := strings.TrimSuffix(string(b), "\n")
	if len(p) < 8 || len(p) > 72 || strings.ContainsAny(p, "\r\n") {
		fmt.Fprintln(os.Stderr, "password must be 8–72 bytes on one line")
		os.Exit(1)
	}
	h, e := bcrypt.GenerateFromPassword([]byte(p), bcrypt.DefaultCost)
	if e != nil {
		fmt.Fprintln(os.Stderr, "hash failed")
		os.Exit(1)
	}
	fmt.Println(string(h))
}
