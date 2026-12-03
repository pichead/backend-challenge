package bcrypt

import "testing"

func TestHasher(t *testing.T) {
	h := New(4) // minimum cost keeps the test fast

	hash, err := h.Hash("correct horse")
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}
	if hash == "correct horse" {
		t.Fatal("hash must not equal the password")
	}
	if err := h.Compare(hash, "correct horse"); err != nil {
		t.Fatalf("Compare(right password) = %v, want nil", err)
	}
	if err := h.Compare(hash, "wrong"); err == nil {
		t.Fatal("Compare(wrong password) = nil, want error")
	}
	if h2 := New(0); h2.cost == 0 {
		t.Fatal("zero cost should fall back to the default")
	}
}
