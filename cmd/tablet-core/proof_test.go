package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"
)

func TestDeviceProof(t *testing.T) {
	s := &registry{db: testDB(t), now: time.Now}
	token := secret(32)
	_, err := s.db.Exec("INSERT INTO tablet_installations(token_hash,device,profile,revision,applied,expires,app) VALUES ($1,'proof-test','cm7',1,1,now(),'scada')", hash(token))
	if err != nil {
		t.Fatal(err)
	}
	defer s.db.Exec("DELETE FROM tablet_installations WHERE device='proof-test'")
	h := s.routes()
	r := httptest.NewRequest("GET", "/v1/me", nil)
	r.Header.Set("X-Tablet-Signing", "v1")
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	key := w.Header().Get("X-Tablet-Signing")
	if len(key) != 72 {
		t.Fatal(w.Code)
	}
	p := requestProof{Device: "proof-test", App: "scada", Profile: "cm7", Revision: 1, At: s.now().Unix(), Nonce: secret(32), Digest: secret(32)}
	check := func(x requestProof, status int) {
		t.Helper()
		b, _ := json.Marshal(x)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", "/v1/verify", bytes.NewReader(b)))
		if w.Code != status {
			t.Fatal(w.Code, status)
		}
	}
	sign := func(x requestProof) requestProof { x.MAC = hex.EncodeToString(x.sign(key)); return x }
	p = sign(p)
	bad := p
	bad.Profile = "cm8"
	check(sign(bad), 403)
	bad = p
	bad.App = "fact"
	check(sign(bad), 403)
	bad = p
	bad.At -= 90
	check(sign(bad), 403)
	bad = p
	bad.Digest = secret(32)
	check(bad, 403)
	check(p, 204)
	check(p, 403)
	if _, err = s.db.Exec("UPDATE tablet_installations SET revision=2 WHERE device='proof-test'"); err != nil {
		t.Fatal(err)
	}
	p.Nonce = secret(32)
	check(sign(p), 403)
	p.Revision = 2
	check(sign(p), 403)
}
