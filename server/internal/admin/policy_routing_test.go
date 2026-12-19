package admin

import "testing"

func TestPolicyGroupGrantsAndBalancing(t *testing.T) {
	e := newAdminEnv(t)
	e.call("POST", "policies", `{"id":"cold","driver":"local","name":"cold","label":"归档","region":"east","allowed_mime_types":["IMAGE/*"]}`, 201, nil)
	e.call("PATCH", "policies/cold", `{"allowed_mime_types":["broken"]}`, 400, nil)
	var g group
	e.call("PATCH", "groups/grp-user", `{"policy_ids":["pol-local","cold"],"balance_weights":{"cold":9,"pol-local":0},"balance_region":"east","allow_policy_migration":true}`, 200, &g)
	if len(g.PolicyIDs) != 2 || g.Weights["cold"] != 9 || !g.Migration {
		t.Fatalf("%+v", g)
	}
	e.call("PATCH", "groups/grp-user", `{"balance_weights":{"cold":0}}`, 400, nil)
	e.call("PATCH", "groups/grp-user", `{"balance_region":"west"}`, 400, nil)
	e.call("PATCH", "groups/grp-user", `{"policy_ids":["cold"]}`, 400, nil)
	e.call("PATCH", "groups/grp-user", `{"balance_weights":{"pol-s3":10}}`, 400, nil)
	e.call("DELETE", "policies/cold", "", 409, nil)
	var groups []group
	e.call("GET", "groups", "", 200, &groups)
	for _, v := range groups {
		if v.ID == "grp-user" && (v.Weights["cold"] != 9 || v.Region != "east" || !v.Migration) {
			t.Fatalf("lost settings: %+v", v)
		}
	}
	e.call("PATCH", "groups/grp-user", `{"policy_ids":["pol-local"],"balance_weights":{},"allow_policy_migration":false}`, 200, &g)
	e.call("DELETE", "policies/cold", "", 204, nil)
}
