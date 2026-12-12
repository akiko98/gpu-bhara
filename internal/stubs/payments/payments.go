// Package payments is a STUB.
//
// The design: renters top up in BDT through SSLCommerz or bKash checkout;
// hosts are paid weekly to bKash, Nagad or a bank account after a 7-day hold.
// Stripe does not serve Bangladesh, and crypto payouts are not allowed.
//
// In this version the control server keeps a ledger of what hosts have
// earned (the admin page can add test credit) and stores the host's payout
// account, but never moves money.
package payments

import "errors"

var ErrNotBuilt = errors.New("payouts are not connected yet (stub): no money is sent")

// HoldDays is how long earnings wait before they can be paid out (guess).
const HoldDays = 7

// Live is false until a payout provider is connected.
const Live = false

// SendPayout would pay a host through bKash/Nagad disbursement or a bank. STUB.
func SendPayout(kind, account string, amountBDT float64) error { return ErrNotBuilt }

// ValidKind reports whether a payout method kind is one we plan to support.
func ValidKind(k string) bool { return k == "bkash" || k == "nagad" || k == "bank" }
