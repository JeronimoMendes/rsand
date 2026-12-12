// Package peercred identifies the Unix account on the other end of a Unix
// socket. The daemon runs on Linux; macOS is supported for local tests.
package peercred

import (
	"net"
	"os/user"
	"slices"
	"strconv"
)

// User returns the account that connected to conn.
func User(conn *net.UnixConn) (*user.User, error) {
	id, err := uid(conn)
	if err != nil {
		return nil, err
	}
	return user.LookupId(strconv.Itoa(id))
}

// InGroup reports whether u is a member of group, primary or supplementary.
// It reads the group database on every call, so membership changes apply at once.
func InGroup(u *user.User, group string) (bool, error) {
	g, err := user.LookupGroup(group)
	if err != nil {
		return false, err
	}
	gids, err := u.GroupIds()
	if err != nil {
		return false, err
	}
	return slices.Contains(gids, g.Gid), nil
}
