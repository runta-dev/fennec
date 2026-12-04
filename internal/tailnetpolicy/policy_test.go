package tailnetpolicy

import (
	"reflect"
	"slices"
	"testing"
)

func TestTenantIsolation(t *testing.T) {
	inventory := Inventory{Administrators: []string{"admin@example.com"}, Tenants: []Tenant{
		{ID: "account-a", Users: []string{"a@example.com"}, SSHUsers: []string{"worker"}},
		{ID: "account-b", Users: []string{"b@example.com"}, SSHUsers: []string{"worker"}},
	}}
	policy, err := Generate(inventory)
	if err != nil {
		t.Fatal(err)
	}
	for _, tenant := range inventory.Tenants {
		group, cloud, worker := Names(tenant.ID)
		allowed := []string{group, cloud, worker}
		for _, grant := range policy.Grants {
			if !slices.Contains(grant.Src, cloud) {
				continue
			}
			if !reflect.DeepEqual(grant.Src, allowed) || !reflect.DeepEqual(grant.Dst, allowed) {
				t.Fatalf("cross-tenant grant: %+v", grant)
			}
		}
		if !reflect.DeepEqual(policy.TagOwners[worker], inventory.Administrators) {
			t.Fatal("tenant must not be able to assign its own worker tags")
		}
		for _, rule := range policy.SSH {
			if slices.Contains(rule.Src, cloud) && (!slices.Equal(rule.Dst, []string{cloud, worker}) || !slices.Equal(rule.Users, []string{"worker"})) {
				t.Fatalf("cross-tenant SSH rule: %+v", rule)
			}
		}
	}
	if len(policy.Tests) != 6 {
		t.Fatalf("must test both user identities and both tagged node classes: %d", len(policy.Tests))
	}
	for _, check := range policy.Tests {
		if len(check.Deny) != 4 {
			t.Fatalf("missing foreign user/worker/cloud/admin denial: %+v", check)
		}
	}
}

func TestNewUsersOnlyOwnDevices(t *testing.T) {
	policy, err := Generate(Inventory{Administrators: []string{"admin@example.com"}})
	if err != nil || len(policy.Grants) != 1 || len(policy.SSH) != 0 {
		t.Fatalf("new accounts must have only the self grant and no SSH authorization: %+v %v", policy, err)
	}
	if !slices.Equal(policy.Grants[0].Src, []string{"autogroup:member"}) || !slices.Equal(policy.Grants[0].Dst, []string{"autogroup:self"}) {
		t.Fatal("new accounts must never inherit access to foreign users or tagged workers")
	}
	policy, err = Generate(Inventory{Administrators: []string{"admin@example.com"}, Tenants: []Tenant{{ID: "new", Users: []string{"new@example.com"}}}})
	if err != nil || len(policy.SSH) != 0 {
		t.Fatalf("Tailscale SSH requires explicit OS account approval: %+v %v", policy, err)
	}
}

func TestRejectAmbiguousOwnership(t *testing.T) {
	for _, tenants := range [][]Tenant{
		{{ID: "a", Users: []string{"a@example.com"}}, {ID: "b", Users: []string{"A@example.com"}}},
		{{ID: "a", Users: []string{"a@example.com"}}, {ID: "a", Users: []string{"b@example.com"}}},
		{{ID: "a", Users: []string{"admin@example.com"}}},
		{{ID: "a", Users: []string{"*"}}},
		{{ID: "a", Users: []string{"a@example.com"}, SSHUsers: []string{"autogroup:nonroot"}}},
		{{ID: "a"}},
	} {
		if _, err := Generate(Inventory{Administrators: []string{"admin@example.com"}, Tenants: tenants}); err == nil {
			t.Fatalf("accepted ambiguous inventory: %+v", tenants)
		}
	}
}
