# goencrypt

Encrypt JSON values and recover the original JSON bytes with the same secret.

`github.com/the-lanky/go-utils/v3/goencrypt`

```go
package example

import "github.com/the-lanky/go-utils/v3/goencrypt"

func roundTrip(secret string) ([]byte, error) {
	c := goencrypt.New(secret)
	encrypted, err := c.Encrypt(map[string]any{"id": 1})
	if err != nil {
		return nil, err
	}
	return c.Decrypt(encrypted)
}
```

`New` requires a secret of exactly 16, 24, or 32 bytes and panics for any other length.
`Decrypt` returns JSON bytes. Each encryption uses a fresh random IV stored in front of the ciphertext, so any instance with the same secret can decrypt.
