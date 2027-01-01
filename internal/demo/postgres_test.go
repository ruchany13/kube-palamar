package demo

import (
	"strings"
	"testing"
)

// pgp's simple flow on the made-up servers: connect, look, make a database, renew, put it in a vault.
func TestPostgres(t *testing.T) {
	c := start(t)
	type state struct {
		Servers []struct {
			Name, Mark string
			Prod       bool
		}
		ServiceList bool `json:"service_list"`
	}
	var st state
	c.call(200, "GET", "/pgp/api/servers", "", "", &st)
	if len(st.Servers) != 2 || st.ServiceList || !st.Servers[0].Prod || !st.Servers[1].Prod {
		t.Fatalf("%+v", st)
	}
	for host, text := range map[string]string{"pg-demo-old": "PostgreSQL 14", "pg-demo-plain": "TLS", "pg-nowhere": "not found"} {
		var e struct{ Error any }
		status := 502
		if host == "pg-demo-old" {
			status = 422
		}
		c.call(status, "POST", "/pgp/api/servers", `{"address":"`+host+`.example.internal","user":"pgadmin","password":"demo","prod":false}`, "", &e)
		if s, _ := e.Error.(string); s != "" && !strings.Contains(s, text) {
			t.Errorf("%s: %v", host, e.Error)
		}
	}
	var out struct {
		List struct {
			Server    string
			Databases []struct{ Name, User string }
		}
	}
	c.call(200, "POST", "/pgp/api/servers", `{"address":"pg-demo-new.example.internal","user":"pgadmin","password":"demo","prod":false}`, "", &out)
	if out.List.Server != "pg-demo-new" || len(out.List.Databases) != 1 {
		t.Fatalf("%+v", out)
	}
	base := "/pgp/api/servers/pg-demo-new"
	var login struct{ ID, User, Password, Warning string }
	c.call(200, "POST", base+"/databases", `{"database":"orders"}`, "", &login)
	if login.User != "orders" || login.Warning != "" || len(login.Password) != 64 {
		t.Fatalf("%+v", login)
	}
	c.call(409, "POST", base+"/databases", `{"database":"orders"}`, "", nil)
	var saved struct{ Saved bool }
	c.call(200, "POST", "/pgp/api/logins/"+login.ID+"/vault", `{"vault":"kv-demo-test-01","name":"orders-connection","format":"uri"}`, "", &saved)
	if !saved.Saved {
		t.Fatal("not saved")
	}
	c.call(200, "POST", base+"/renew", `{"database":"orders","user":"orders"}`, "RENEW", &login)
	var try struct{ OK bool }
	c.call(200, "POST", base+"/try", `{"database":"orders","user":"orders","password":"`+login.Password+`"}`, "", &try)
	if !try.OK {
		t.Fatal("the new password does not work")
	}
}
