package tailnetpolicy

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

type Inventory struct {
	Administrators []string `json:"administrators"`
	Tenants        []Tenant `json:"tenants"`
}

type Tenant struct {
	ID       string   `json:"id"`
	Users    []string `json:"users"`
	SSHUsers []string `json:"ssh_users"`
}

type Policy struct {
	Groups    map[string][]string `json:"groups"`
	TagOwners map[string][]string `json:"tagOwners"`
	Grants    []Grant             `json:"grants"`
	SSH       []SSHRule           `json:"ssh"`
	Tests     []Test              `json:"tests"`
}

type Grant struct {
	Src []string `json:"src"`
	Dst []string `json:"dst"`
	IP  []string `json:"ip"`
}

type SSHRule struct {
	Action string   `json:"action"`
	Src    []string `json:"src"`
	Dst    []string `json:"dst"`
	Users  []string `json:"users"`
}

type Test struct {
	Src    string   `json:"src"`
	Accept []string `json:"accept,omitempty"`
	Deny   []string `json:"deny,omitempty"`
}

var loginPattern = regexp.MustCompile(`^[A-Za-z0-9._+%-]+@[A-Za-z0-9.-]+$`)
var accountPattern = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)

func Names(id string) (group, cloud, worker string) {
	digest := sha256.Sum256([]byte(id))
	suffix := fmt.Sprintf("fennec-%x", digest[:16])
	return "group:" + suffix, "tag:" + suffix + "-cloud", "tag:" + suffix + "-worker"
}

func Generate(inventory Inventory) (Policy, error) {
	policy := Policy{Groups: map[string][]string{}, TagOwners: map[string][]string{}, Grants: []Grant{{Src: []string{"autogroup:member"}, Dst: []string{"autogroup:self"}, IP: []string{"*"}}}, SSH: []SSHRule{}, Tests: []Test{}}
	if len(inventory.Administrators) == 0 {
		return Policy{}, fmt.Errorf("at least one explicit policy administrator is required")
	}
	owners := map[string]string{}
	for _, admin := range inventory.Administrators {
		if !loginPattern.MatchString(admin) {
			return Policy{}, fmt.Errorf("invalid policy administrator")
		}
		owners[strings.ToLower(admin)] = "administrator"
	}
	ids := map[string]bool{}
	tenants := append([]Tenant(nil), inventory.Tenants...)
	sort.Slice(tenants, func(first, second int) bool { return tenants[first].ID < tenants[second].ID })
	for _, tenant := range tenants {
		if strings.TrimSpace(tenant.ID) == "" || tenant.ID != strings.TrimSpace(tenant.ID) || len(tenant.ID) > 256 || ids[tenant.ID] || len(tenant.Users) == 0 {
			return Policy{}, fmt.Errorf("each tenant needs a unique ID and at least one user")
		}
		ids[tenant.ID] = true
		for _, user := range tenant.Users {
			if !loginPattern.MatchString(user) || owners[strings.ToLower(user)] != "" {
				return Policy{}, fmt.Errorf("tenant users must be valid, unique and separate from administrators")
			}
			owners[strings.ToLower(user)] = tenant.ID
		}
		for _, user := range tenant.SSHUsers {
			if !accountPattern.MatchString(user) {
				return Policy{}, fmt.Errorf("SSH users must be explicit OS account names")
			}
		}
		group, cloud, worker := Names(tenant.ID)
		policy.Groups[group] = append([]string(nil), tenant.Users...)
		policy.TagOwners[cloud] = append([]string(nil), inventory.Administrators...)
		policy.TagOwners[worker] = append([]string(nil), inventory.Administrators...)
		members := []string{group, cloud, worker}
		policy.Grants = append(policy.Grants, Grant{Src: members, Dst: members, IP: []string{"*"}})
		if len(tenant.SSHUsers) > 0 {
			policy.SSH = append(policy.SSH,
				SSHRule{Action: "accept", Src: members, Dst: []string{cloud, worker}, Users: tenant.SSHUsers},
				SSHRule{Action: "accept", Src: []string{group}, Dst: []string{"autogroup:self"}, Users: tenant.SSHUsers})
		}
	}
	for _, tenant := range tenants {
		_, cloud, worker := Names(tenant.ID)
		sources := append(append([]string(nil), tenant.Users...), cloud, worker)
		for _, source := range sources {
			check := Test{Src: source, Accept: []string{cloud + ":22", worker + ":22"}}
			for _, other := range tenants {
				if other.ID == tenant.ID {
					continue
				}
				_, otherCloud, otherWorker := Names(other.ID)
				check.Deny = append(check.Deny, otherCloud+":22", otherWorker+":22")
				for _, user := range other.Users {
					check.Deny = append(check.Deny, user+":22")
				}
			}
			for _, admin := range inventory.Administrators {
				check.Deny = append(check.Deny, admin+":22")
			}
			policy.Tests = append(policy.Tests, check)
		}
	}
	return policy, nil
}
