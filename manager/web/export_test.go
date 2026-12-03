package web

import "github.com/luanti-hosting/luanti-hosting/manager/core"

// SetCaptchaVerifier lets tests bypass the captcha.
func (a *Api) SetCaptchaVerifier(v core.CaptchaVerifier) { a.verifyCaptcha = v }
