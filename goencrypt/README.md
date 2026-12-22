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
- Each encryption uses a fresh random IV or nonce stored in front of the
  ciphertext, so any instance with the same secret can decrypt.
- Load the secret from configuration, never from source code.

## Authenticated encryption (AES-GCM)

By default `Encrypt` uses AES-CFB, which hides the contents but **does not
detect a modified ciphertext**: a changed message decrypts to garbage instead
of failing. `WithAEAD()` switches `Encrypt` to AES-GCM, which refuses any
message that was changed or encrypted with another secret.

```go
package example

import (
	"errors"

	"github.com/the-lanky/go-utils/v3/goencrypt"
)

func readToken(token string) ([]byte, error) {
	c := goencrypt.New("0123456789abcdef", goencrypt.WithAEAD())
	plain, err := c.Decrypt(token)
	if errors.Is(err, goencrypt.ErrAuthFailed) {
		return nil, errors.New("token was modified")
	}
	return plain, err
}
```

- AES-GCM output is `v2:` followed by base64 of the nonce, ciphertext and tag.
  AES-CFB output has no prefix (a colon never appears in base64).
- `Decrypt` reads both formats with or without `WithAEAD()`. To switch, first
  upgrade everything that decrypts, then turn on `WithAEAD()` where you
  encrypt.
- AES-GCM becomes the default in the next major version.
- Errors work with `errors.Is`: `ErrInvalidCiphertext` for input that isn't
  valid base64 or is too short, `ErrAuthFailed` for a modified AES-GCM message
  or a wrong secret. An AES-CFB message can't be checked, so use `WithAEAD()`
  for tokens or anything a client can send back.
