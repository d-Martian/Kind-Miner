package gui

import (
	"fyne.io/fyne/v2/lang"
	"github.com/d-Martian/Kind-Miner/internal/config"
)

// ValidateAddress checks a Monero payout address — see config.CheckAddress —
// and returns the matching message from copy.go, or "" if P2Pool can pay it.
func ValidateAddress(addr string) string {
	switch config.CheckAddress(addr) {
	case nil:
		return ""
	case config.ErrAddressEmpty:
		return lang.L(WalletErrEmpty)
	case config.ErrAddressPrefix:
		return lang.L(WalletErrPrefix)
	case config.ErrAddressLength:
		return lang.L(WalletErrLength)
	case config.ErrAddressChecksum:
		return lang.L(WalletErrChecksum)
	case config.ErrAddressSubaddress:
		return lang.L(WalletErrSubaddress)
	case config.ErrAddressIntegrated:
		return lang.L(WalletErrIntegrated)
	default:
		return lang.L(WalletErrCharset)
	}
}
