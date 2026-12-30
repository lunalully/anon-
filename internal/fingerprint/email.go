package fingerprint

import "strings"

var freeMailDomains = map[string]struct{}{
	"gmail.com": {}, "googlemail.com": {}, "outlook.com": {}, "hotmail.com": {}, "live.com": {},
	"yahoo.com": {}, "yahoo.com.br": {}, "icloud.com": {}, "me.com": {}, "mac.com": {},
	"proton.me": {}, "protonmail.com": {}, "pm.me": {}, "aol.com": {}, "gmx.com": {}, "gmx.net": {},
	"mail.com": {}, "yandex.com": {}, "yandex.ru": {}, "zoho.com": {}, "fastmail.com": {},
	"tutanota.com": {}, "tuta.com": {}, "uol.com.br": {}, "bol.com.br": {}, "terra.com.br": {},
	"ig.com.br": {}, "globo.com": {}, "hotmail.com.br": {}, "outlook.com.br": {}, "live.com.br": {},
	"yahoo.co.uk": {}, "yahoo.fr": {}, "yahoo.de": {}, "web.de": {}, "orange.fr": {}, "libero.it": {},
}

var disposableMailDomains = map[string]struct{}{
	"mailinator.com": {}, "guerrillamail.com": {}, "10minutemail.com": {}, "tempmail.com": {},
	"throwawaymail.com": {}, "yopmail.com": {}, "sharklasers.com": {}, "dispostable.com": {},
	"trashmail.com": {}, "temp-mail.org": {}, "getnada.com": {}, "maildrop.cc": {},
	"fakeinbox.com": {}, "mohmal.com": {}, "emailondeck.com": {}, "mailnesia.com": {},
	"tempr.email": {}, "discard.email": {}, "getairmail.com": {}, "mintemail.com": {},
}

// EmailDomainClass returns a coarse, non-authoritative classification used
// only as a note: "free webmail", "disposable/throwaway" or "custom/other".
func EmailDomainClass(domain string) string {
	d := strings.ToLower(strings.TrimSpace(domain))
	if _, ok := disposableMailDomains[d]; ok {
		return "disposable/throwaway"
	}
	if _, ok := freeMailDomains[d]; ok {
		return "free webmail"
	}
	return "custom/other"
}
