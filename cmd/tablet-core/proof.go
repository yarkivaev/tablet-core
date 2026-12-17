package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"time"
)

// Digest is computed independently by the receiving application from the
// exact method, request target and bytes. Never send the body or token here.
type requestProof struct {
	Device, App, Profile, Digest, Nonce, MAC string
	Revision                                 int
	At                                       int64
}

var digestHex = regexp.MustCompile("^[0-9a-f]{64}$")

func (p requestProof) sign(key string) []byte {
	h := hmac.New(sha256.New, []byte(key))
	fmt.Fprintf(h, "tablet-v1\n%s\n%s\n%s\n%d\n%d\n%s\n%s", p.Device, p.App, p.Profile, p.Revision, p.At, p.Nonce, p.Digest)
	return h.Sum(nil)
}

func (s *registry) verifyProof(w http.ResponseWriter, r *http.Request) {
	var p requestProof
	if !decode(w, r, &p) {
		return
	}
	now := s.now()
	deny := func() { w.WriteHeader(http.StatusForbidden) }
	if !name.MatchString(p.Device) || !name.MatchString(p.App) || !profile.MatchString(p.Profile) || p.Revision < 1 ||
		!digestHex.MatchString(p.Digest) || !digestHex.MatchString(p.Nonce) || !digestHex.MatchString(p.MAC) ||
		p.At < now.Unix()-60 || p.At > now.Unix()+15 {
		deny()
		return
	}
	ctx := r.Context()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		storageError(w, err)
		return
	}
	defer tx.Rollback()
	var key string
	err = tx.QueryRowContext(ctx, `SELECT proof_key FROM tablet_installations WHERE device=$1 AND app=$2 AND profile=$3 AND revision=$4 AND applied=revision FOR SHARE`, p.Device, p.App, p.Profile, p.Revision).Scan(&key)
	if errors.Is(err, sql.ErrNoRows) {
		deny()
		return
	}
	if err != nil {
		storageError(w, err)
		return
	}
	mac, _ := hex.DecodeString(p.MAC)
	if !hmac.Equal(mac, p.sign(key)) {
		deny()
		return
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM tablet_used_proofs WHERE expires < $1", now); err != nil {
		storageError(w, err)
		return
	}
	var inserted int
	err = tx.QueryRowContext(ctx, "INSERT INTO tablet_used_proofs VALUES ($1,$2) ON CONFLICT DO NOTHING RETURNING 1", p.MAC, now.Add(2*time.Minute)).Scan(&inserted)
	if errors.Is(err, sql.ErrNoRows) {
		deny()
		return
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		storageError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
