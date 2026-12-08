package commands

import (
	"context"
	"flag"
	"fmt"
	"strconv"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/console"

	"app/identity"
)

// IssueToken prints a bearer token for a rider or driver, for local testing.
type IssueToken struct {
	ttl time.Duration
}

func (*IssueToken) Name() string        { return "token:issue" }
func (*IssueToken) Description() string { return "Issue a bearer token for a rider or a driver" }

func (t *IssueToken) Flags(flags *flag.FlagSet) {
	flags.DurationVar(&t.ttl, "ttl", 24*time.Hour, "How long the token stays valid")
}

func (*IssueToken) Arguments() []laravel.Argument {
	return []laravel.Argument{
		{Name: "ROLE", Description: "rider or driver", Required: true},
		{Name: "ID", Description: "The rider's or driver's ID", Required: true},
	}
}

func (t *IssueToken) Run(ctx context.Context, c *console.Console) error {
	role := identity.Role(c.Args[0])
	if role != identity.RoleRider && role != identity.RoleDriver {
		return fmt.Errorf("role must be rider or driver, got %q", role)
	}
	id, err := strconv.ParseInt(c.Args[1], 10, 64)
	if err != nil {
		return fmt.Errorf("invalid id %q", c.Args[1])
	}

	token, err := identity.Issue(ctx, role, id, t.ttl)
	if err != nil {
		return err
	}
	c.Line(token)

	return nil
}
