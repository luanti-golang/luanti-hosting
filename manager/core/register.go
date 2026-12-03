package core

import (
	"github.com/luanti-hosting/luanti-hosting/manager/types"
	"golang.org/x/crypto/bcrypt"
)

// CaptchaVerifier checks a captcha answer. Production uses dchest/captcha;
// tests pass a stub.
type CaptchaVerifier func(id, answer string) bool

// RegisterLocal validates the request and creates a local user. A validation
// failure is reported in the response, not as an error.
func (c *Core) RegisterLocal(rr *types.RegisterRequest, verify CaptchaVerifier) (*types.User, *types.RegisterResponse, error) {
	resp := &types.RegisterResponse{Success: true}

	if !ValidateName(rr.Name) {
		resp.ErrInvalidUsername = true
		resp.Success = false
	} else {
		existing, err := c.repos.UserRepo.GetByName(rr.Name)
		if err != nil {
			return nil, nil, err
		}
		if existing != nil {
			resp.ErrUsernameTaken = true
			resp.Success = false
		}
	}
	if len(rr.Password) < MinPasswordLength {
		resp.ErrPasswordTooShort = true
		resp.Success = false
	}
	// always verify, so a captcha cannot be reused across attempts
	if !verify(rr.CaptchaID, rr.CaptchaAnswer) {
		resp.ErrCaptcha = true
		resp.Success = false
	}
	if !resp.Success {
		return nil, resp, nil
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(rr.Password), bcrypt.DefaultCost)
	if err != nil {
		return nil, nil, err
	}
	u, err := c.CreateUser(rr.Name, "", string(hash), types.UserTypeLocal)
	if err != nil {
		return nil, nil, err
	}
	return u, resp, nil
}
