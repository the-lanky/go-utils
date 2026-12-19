# goencrypt

Encrypt JSON values and recover the original JSON bytes with the same secret.

`github.com/the-lanky/go-utils/v3/goencrypt`

```go
package example

import "github.com/the-lanky/go-utils/v3/goencrypt"

func roundTrip() ([]byte, error) {
	c := goencrypt.New("0123456789abcdef") // 16, 24 or 32 bytes
	encrypted, err := c.Encrypt(map[string]any{"id": 1})
	if err != nil {
		return nil, err
	}
	return c.Decrypt(encrypted) // {"id":1}
}
```

- `New(secret)` needs a secret of exactly 16, 24 or 32 bytes (AES-128, -192
  or -256) and panics for any other length.
- `Encrypt(v)` encodes `v` as JSON and returns the ciphertext as a string.
- `Decrypt(s)` and `DecryptFromBytes(b)` return the JSON bytes; unmarshal them
  into your type.
- Each encryption uses a fresh random IV stored in front of the ciphertext, so
  any instance with the same secret can decrypt.

> **Note:** the mode is AES-CFB **without authentication**. It hides the
> contents but does not detect a modified ciphertext. Don't rely on it for
> integrity, for example for tokens or anything a client can send back. Load
> the secret from configuration, never from source code.
