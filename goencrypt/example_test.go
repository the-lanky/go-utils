package goencrypt_test

import (
	"errors"
	"fmt"
	"strings"

	"github.com/the-lanky/go-utils/v3/goencrypt"
)

func Example() {
	c := goencrypt.New("0123456789abcdef") // 16, 24 or 32 bytes
	encrypted, err := c.Encrypt(map[string]any{"id": 1})
	if err != nil {
		panic(err)
	}
	plain, err := c.Decrypt(encrypted)
	fmt.Println(string(plain), err)
	// Output: {"id":1} <nil>
}

func ExampleWithAEAD() {
	writer := goencrypt.New("0123456789abcdef", goencrypt.WithAEAD())
	encrypted, err := writer.Encrypt(map[string]any{"id": 1})
	if err != nil {
		panic(err)
	}
	fmt.Println(strings.HasPrefix(encrypted, "v2:"))

	// A reader without WithAEAD reads both formats.
	reader := goencrypt.New("0123456789abcdef")
	plain, err := reader.Decrypt(encrypted)
	fmt.Println(string(plain), err)

	// A modified message is refused.
	_, err = reader.Decrypt(encrypted[:len(encrypted)-4] + "AAAA")
	fmt.Println(errors.Is(err, goencrypt.ErrAuthFailed))
	// Output:
	// true
	// {"id":1} <nil>
	// true
}
