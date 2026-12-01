package sks32008e2x

import (
	"context"
	"strings"

	"github.com/becloudless/switchkit/client"
	"github.com/becloudless/switchkit/driver"
)

// creds and setPass give the driver the credentials of the session; the
// switch asks for the current password to change it, and the session must log
// in again with the new one.
func (s *session) creds() (user, pass string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.user, s.pass
}

func (s *session) setPass(pass string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pass = pass
}

// PutCredentials changes the password of the account the driver is logged in
// with. The account name cannot be changed.
func (d *Driver) PutCredentials(ctx context.Context, req client.PutCredentialsRequestObject) (client.PutCredentialsResponseObject, error) {
	if req.Body == nil {
		return nil, driver.Invalid("", "a body is required")
	}
	if d.sess == nil {
		return nil, driver.Unsupported("credentials")
	}
	if req.Body.Password == "" {
		return nil, driver.Invalid("password", "the password must not be empty")
	}
	if len(req.Body.Password) > 15 || strings.ContainsAny(req.Body.Password, " \t\r\n") {
		return nil, driver.UnsupportedValue("password", "the switch takes at most 15 characters, without spaces")
	}
	user, pass := d.sess.creds()
	if req.Body.Username != nil && md5hex(*req.Body.Username) != user {
		return nil, driver.UnsupportedValue("username", "the account name cannot be changed on this switch")
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	next := md5hex(req.Body.Password)
	r, err := d.c.SetUserPasswordWithResponse(ctx, SetUserPasswordJSONRequestBody{Usr: user, CurPwd: pass, NewPwd: next})
	if err != nil {
		return nil, err
	}
	if err := written("change the password", r.StatusCode(), r.Body); err != nil {
		return nil, err
	}
	d.sess.setPass(next)
	return client.PutCredentials204Response{}, nil
}
