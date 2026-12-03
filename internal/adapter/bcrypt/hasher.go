// Package bcrypt implements service.PasswordHasher with golang.org/x/crypto/bcrypt.
package bcrypt

import xbcrypt "golang.org/x/crypto/bcrypt"

type Hasher struct{ cost int }

// New returns a Hasher; cost <= 0 uses bcrypt's default.
func New(cost int) Hasher {
	if cost <= 0 {
		cost = xbcrypt.DefaultCost
	}
	return Hasher{cost: cost}
}

func (h Hasher) Hash(password string) (string, error) {
	b, err := xbcrypt.GenerateFromPassword([]byte(password), h.cost)
	return string(b), err
}

func (h Hasher) Compare(hash, password string) error {
	return xbcrypt.CompareHashAndPassword([]byte(hash), []byte(password))
}
