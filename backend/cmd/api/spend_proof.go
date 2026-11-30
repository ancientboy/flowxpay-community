package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
)

// A card authorization is bound to one checkout and a wallet signature to the
// sandbox network, asset, destination and atomic amount. This format is local;
// a real provider must use its published credential and settlement protocol.
var errSpendEvidence = errors.New("sandbox settlement evidence does not match approved terms")

type sandboxSpendTerms struct {
	Kind, Intent, Attempt, Account, Destination, Asset, Network string
	Atomic                                                      int64
}

func sandboxTerms(i spendInstruction) sandboxSpendTerms {
	terms := sandboxSpendTerms{i.Rail, i.Intent, i.Attempt, i.Account, i.Destination, "USD", "sandbox-card", i.Amount}
	if i.Rail == "stablecoin" {
		terms.Asset = "USDC-test"
		terms.Network = "sandbox-local"
		terms.Atomic = i.Amount * 10000
	}
	return terms
}
func (t sandboxSpendTerms) bytes() []byte {
	return []byte(fmt.Sprintf("flowxpay-test-spend-v1\n%s\n%s\n%s\n%s\n%s\n%s\n%s\n%d", t.Kind, t.Intent, t.Attempt, t.Account, t.Destination, t.Asset, t.Network, t.Atomic))
}
func createSandboxSigner(ctx context.Context, tx *sql.Tx, account string) error {
	seed := make([]byte, ed25519.SeedSize)
	if _, err := rand.Read(seed); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO spend_sim_keys(account_id,seed) VALUES($1,$2) ON CONFLICT DO NOTHING", account, seed)
	return err
}
func authorizeSandboxSpend(ctx context.Context, tx *sql.Tx, i spendInstruction) (sandboxSpendTerms, []byte, error) {
	var seed []byte
	terms := sandboxTerms(i)
	err := tx.QueryRowContext(ctx, "SELECT seed FROM spend_sim_keys WHERE account_id=$1", i.Account).Scan(&seed)
	if err != nil {
		return terms, nil, err
	}
	signing := ed25519.NewKeyFromSeed(seed)
	return terms, ed25519.Sign(signing, terms.bytes()), nil
}
func validateSandboxSpend(pub ed25519.PublicKey, sig []byte, terms sandboxSpendTerms) error {
	if len(pub) != ed25519.PublicKeySize || terms.Atomic <= 0 || !ed25519.Verify(pub, terms.bytes(), sig) {
		return errSpendEvidence
	}
	return nil
}
func verifyOriginalProof(ctx context.Context, tx *sql.Tx, id string) error {
	var i spendInstruction
	var seed, proof []byte
	var asset, network string
	var atomic int64
	err := tx.QueryRowContext(ctx, `SELECT i.id,t.id,i.account_id,q.destination,q.rail,q.amount,k.seed,p.proof,p.asset,p.network,p.atomic_amount
 FROM spend_intents i JOIN spend_quotes q ON q.id=i.quote_id JOIN spend_attempts t ON t.intent_id=i.id AND t.account_id=i.account_id
 JOIN spend_sim_keys k ON k.account_id=i.account_id JOIN spend_sim_proofs p ON p.attempt_id=t.id WHERE i.id=$1`, id).Scan(&i.Intent, &i.Attempt, &i.Account, &i.Destination, &i.Rail, &i.Amount, &seed, &proof, &asset, &network, &atomic)
	if err != nil {
		return err
	}
	terms := sandboxTerms(i)
	if asset != terms.Asset || network != terms.Network || atomic != terms.Atomic {
		return errSpendEvidence
	}
	return validateSandboxSpend(ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey), proof, terms)
}
