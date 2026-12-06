// Package signer is the reference implementation of the signing
// endpoint a workspace runs when it brings its own key. The
// platform POSTs what is to be signed at publish time and reads
// the signatures back; the key never leaves the workspace.
//
// The workspace holds one ECDSA key on P-384, which signs with
// SHA-384 and answers raw signatures of 96 bytes, r then s. Two
// request shapes arrive on one route. Whole-document signatures
// (ecdsa-jcs-2019) take a canonical body and proof
// configurations and answer one proof value per configuration.
// A base proof (ecdsa-sd-2023) takes the proof and mandatory
// hashes and the non-mandatory statements of a passport and
// answers the components the platform assembles into a
// selective-disclosure proof, signed with a P-384 key generated
// for that one proof and the workspace key.
//
// Every request is signed by the platform host that serves the
// workspace; Verifier checks that signature, the timestamp and
// the nonce before Signer touches the key. Handler wires both
// into an http.Handler; the command-line tool serves it as
// `transpareo signer serve`.
package signer
