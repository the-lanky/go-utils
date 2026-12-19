package goencrypt_test

import (
	"fmt"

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
