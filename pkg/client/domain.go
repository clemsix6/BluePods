package client

import (
	"fmt"

	"BluePods/internal/genesis"
)

const (
	// domainRegisterOpKind mirrors internal/consensus's domainRegisterOp:
	// DeclaredOp.kind=2 binds an unregistered name to an object for a rental
	// term.
	domainRegisterOpKind byte = 2

	// domainRenewOpKind mirrors internal/consensus's domainRenewOp:
	// DeclaredOp.kind=3 extends a name's lease, leaving its object and owner
	// untouched.
	domainRenewOpKind byte = 3

	// domainUpdateOpKind mirrors internal/consensus's domainUpdateOp:
	// DeclaredOp.kind=4 repoints a name at another object, leaving its owner
	// and lease untouched.
	domainUpdateOpKind byte = 4

	// domainTransferOpKind mirrors internal/consensus's domainTransferOp:
	// DeclaredOp.kind=5 hands a name to a new owner, leaving its object and
	// lease untouched.
	domainTransferOpKind byte = 5

	// domainDeleteOpKind mirrors internal/consensus's domainDeleteOp:
	// DeclaredOp.kind=6 removes a name from the registry.
	domainDeleteOpKind byte = 6
)

// DomainRegister binds name to objectID under the sender's ownership for
// termEpochs, via the protocol's declared domain_register operation. The
// sender must control objectID; a dotted name additionally requires the
// sender to own its namespace (everything after the first label). Domain ops
// carry no object refs and touch no object version — the name and its lease
// live in the domain registry, not the tracker. The caller supplies an owned
// singleton coin (gasCoinID) to pay gas and the term's rent. Returns the
// transaction hash.
func (w *Wallet) DomainRegister(c *Client, name string, objectID [32]byte, termEpochs uint32, gasCoinID [32]byte) ([32]byte, error) {
	op := genesis.DeclaredOp{
		Kind:       domainRegisterOpKind,
		Name:       name,
		ObjectID:   objectID[:],
		TermEpochs: termEpochs,
	}

	txBytes, txHash, err := w.buildOpsTx(nil, gasCoinID, op)
	if err != nil {
		return [32]byte{}, fmt.Errorf("sign domain_register tx:\n%w", err)
	}

	if err := c.submit(txBytes); err != nil {
		return [32]byte{}, fmt.Errorf("submit domain_register tx:\n%w", err)
	}

	return txHash, nil
}

// DomainRenew extends name's lease by termEpochs from its current expiry (or
// from the current epoch, whichever is later), via the protocol's declared
// domain_renew operation. Only the name's owner may renew, which holds during
// the grace window past expiry too. The caller supplies an owned singleton
// coin (gasCoinID) to pay gas and the term's rent. Returns the transaction
// hash.
func (w *Wallet) DomainRenew(c *Client, name string, termEpochs uint32, gasCoinID [32]byte) ([32]byte, error) {
	op := genesis.DeclaredOp{
		Kind:       domainRenewOpKind,
		Name:       name,
		TermEpochs: termEpochs,
	}

	txBytes, txHash, err := w.buildOpsTx(nil, gasCoinID, op)
	if err != nil {
		return [32]byte{}, fmt.Errorf("sign domain_renew tx:\n%w", err)
	}

	if err := c.submit(txBytes); err != nil {
		return [32]byte{}, fmt.Errorf("submit domain_renew tx:\n%w", err)
	}

	return txHash, nil
}

// DomainTransfer hands name to newOwner, via the protocol's declared
// domain_transfer operation. Only the name's current owner may transfer it;
// the new owner may be any key and need not consent, like an object transfer.
// The caller supplies an owned singleton coin (gasCoinID) to pay gas. Returns
// the transaction hash.
func (w *Wallet) DomainTransfer(c *Client, name string, newOwner [32]byte, gasCoinID [32]byte) ([32]byte, error) {
	op := genesis.DeclaredOp{
		Kind:   domainTransferOpKind,
		Name:   name,
		Target: newOwner[:],
	}

	txBytes, txHash, err := w.buildOpsTx(nil, gasCoinID, op)
	if err != nil {
		return [32]byte{}, fmt.Errorf("sign domain_transfer tx:\n%w", err)
	}

	if err := c.submit(txBytes); err != nil {
		return [32]byte{}, fmt.Errorf("submit domain_transfer tx:\n%w", err)
	}

	return txHash, nil
}

// DomainUpdate repoints name at a different object, via the protocol's
// declared domain_update operation. Only the name's owner may repoint it, and
// only onto an object the sender controls (the same rule domain_register
// applies): without it, a name could alias a victim's object and reach it
// mutably through the domain-reference ownership exemption. The lease and
// owner are untouched. The caller supplies an owned singleton coin
// (gasCoinID) to pay gas. Returns the transaction hash.
func (w *Wallet) DomainUpdate(c *Client, name string, objectID [32]byte, gasCoinID [32]byte) ([32]byte, error) {
	op := domainUpdateOpFor(name, objectID)

	txBytes, txHash, err := w.buildOpsTx(nil, gasCoinID, op)
	if err != nil {
		return [32]byte{}, fmt.Errorf("sign domain_update tx:\n%w", err)
	}

	if err := c.submit(txBytes); err != nil {
		return [32]byte{}, fmt.Errorf("submit domain_update tx:\n%w", err)
	}

	return txHash, nil
}

// DomainDelete removes name from the registry, via the protocol's declared
// domain_delete operation. Only the name's owner may delete it. The rent
// already consumed is not refunded — a lease buys epochs, not an asset — and
// the name becomes registrable again immediately. The caller supplies an
// owned singleton coin (gasCoinID) to pay gas. Returns the transaction hash.
func (w *Wallet) DomainDelete(c *Client, name string, gasCoinID [32]byte) ([32]byte, error) {
	op := domainDeleteOpFor(name)

	txBytes, txHash, err := w.buildOpsTx(nil, gasCoinID, op)
	if err != nil {
		return [32]byte{}, fmt.Errorf("sign domain_delete tx:\n%w", err)
	}

	if err := c.submit(txBytes); err != nil {
		return [32]byte{}, fmt.Errorf("submit domain_delete tx:\n%w", err)
	}

	return txHash, nil
}

// domainUpdateOpFor builds a kind-4 declared operation repointing name at
// objectID, factored out of DomainUpdate so tests can exercise the exact
// op-construction logic the real call runs, without a live node to submit
// against.
func domainUpdateOpFor(name string, objectID [32]byte) genesis.DeclaredOp {
	return genesis.DeclaredOp{
		Kind:     domainUpdateOpKind,
		Name:     name,
		ObjectID: objectID[:],
	}
}

// domainDeleteOpFor builds a kind-6 declared operation removing name from the
// registry, factored out of DomainDelete for the same reason
// domainUpdateOpFor is factored out of DomainUpdate.
func domainDeleteOpFor(name string) genesis.DeclaredOp {
	return genesis.DeclaredOp{Kind: domainDeleteOpKind, Name: name}
}
