package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"keel/internal/platform/testdb"
)

const dietFoodBody = `{"kind":"packaged","name":"燕麥奶","brand":"某牌","base_amount":"100","base_unit":"ml",
"nutrients":{"energy":"45.5","protein":"1"},"source":"label","source_urls":[],"units":[{"name":"盒","amount":"250"}]}`

func decode(t *testing.T, body []byte, v any) {
	t.Helper()
	testdb.Require(t, json.Unmarshal(body, v) == nil, "decode %s", body)
}

func TestDietAPI_FoodRoundTrip(t *testing.T) {
	a := newAPI(t)
	id := a.create("alice", "/v1/diet/foods", dietFoodBody)
	rec := a.do("alice", "GET", "/v1/diet/foods/"+id, "")
	testdb.Require(t, rec.Code == http.StatusOK, "get = %d %s", rec.Code, rec.Body)
	var got map[string]any
	decode(t, rec.Body.Bytes(), &got)
	testdb.Require(t, got["name"] == "燕麥奶" && got["base_amount"] == "100" && got["base_unit"] == "ml" && got["status"] == "active",
		"food %v", got)
	n := got["nutrients"].(map[string]any)
	testdb.Require(t, n["energy"] == "45.5" && n["protein"] == "1" && n["fat"] == "0", "nutrients %v", n)
	u := got["units"].([]any)[0].(map[string]any)
	testdb.Require(t, u["name"] == "盒" && u["amount"] == "250", "units %v", u)
	ings, isArr := got["ingredients"].([]any)
	testdb.Require(t, isArr && len(ings) == 0, "ingredients should be []: %v", got["ingredients"])

	rec = a.do("alice", "PUT", "/v1/diet/foods/"+id, `{"kind":"packaged","name":"燕麥奶 2","base_amount":"100","base_unit":"ml","source":"user"}`)
	testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), `"units":[]`) &&
		strings.Contains(rec.Body.String(), `"ingredients":[]`), "put = %d %s", rec.Code, rec.Body)

	rec = a.do("alice", "GET", "/v1/diet/foods?q=燕麥&limit=5", "")
	var list struct {
		Foods []map[string]any `json:"foods"`
	}
	decode(t, rec.Body.Bytes(), &list)
	testdb.Require(t, rec.Code == http.StatusOK && len(list.Foods) == 1 && list.Foods[0]["name"] == "燕麥奶 2", "list %s", rec.Body)

	rec = a.do("alice", "GET", "/v1/diet/foods/"+id+"/usage", "")
	testdb.Require(t, rec.Code == http.StatusOK && rec.Body.String() == "{\"entries\":0}\n", "usage %s", rec.Body)

	rec = a.do("alice", "POST", "/v1/diet/foods/"+id+"/archive", "")
	testdb.Require(t, rec.Code == http.StatusNoContent, "archive = %d %s", rec.Code, rec.Body)
	rec = a.do("alice", "GET", "/v1/diet/foods/"+id, "")
	var arch struct{ Status string }
	decode(t, rec.Body.Bytes(), &arch)
	testdb.Require(t, rec.Code == http.StatusOK && arch.Status == "archived", "archived get %d %s", rec.Code, rec.Body)
	rec = a.do("alice", "GET", "/v1/diet/foods?q=燕麥", "")
	testdb.Require(t, rec.Body.String() == "{\"foods\":[],\"has_more\":false}\n", "archived still searchable: %s", rec.Body)

	rec = a.do("alice", "POST", "/v1/diet/foods", `{"kind":"packaged","name":"x","nutrients":{"energy":"-1"}}`)
	testdb.Require(t, rec.Code == http.StatusBadRequest && jsonField(rec.Body.Bytes()) == "nutrients.energy", "bad nutrient %d %s", rec.Code, rec.Body)
	rec = a.do("alice", "POST", "/v1/diet/foods", `{"kind":"packaged","bogus":1}`)
	testdb.Require(t, rec.Code == http.StatusBadRequest, "unknown field = %d", rec.Code)
}

func jsonField(b []byte) string {
	var e struct {
		Error struct {
			Field string `json:"field"`
		} `json:"error"`
	}
	_ = json.Unmarshal(b, &e)
	return e.Error.Field
}

func TestDietAPI_ReapplyCreatesDraft(t *testing.T) {
	a := newAPI(t)
	id := a.create("alice", "/v1/diet/foods", dietFoodBody)
	meal := `{"kind":"meal","occurred_on":"2026-11-26","payload":{"diet":{"entries":[{"eaten_at":"2026-11-26T08:00:00+08:00","name":"早餐","food_id":"` + id + `","quantity":"2","unit":"盒","source":"user"}]}}}`
	evID := a.create("alice", "/v1/events", meal)
	rec := a.do("alice", "POST", "/v1/events/"+evID+"/confirm", "")
	testdb.Require(t, rec.Code == http.StatusOK, "confirm = %d %s", rec.Code, rec.Body)

	rec = a.do("alice", "GET", "/v1/diet/foods/"+id+"/usage", "")
	testdb.Require(t, rec.Body.String() == "{\"entries\":1}\n", "usage %s", rec.Body)

	rec = a.do("alice", "POST", "/v1/diet/foods/"+id+"/reapply", "")
	testdb.Require(t, rec.Code == http.StatusCreated, "reapply = %d %s", rec.Code, rec.Body)
	var ev struct{ Kind, Status string }
	decode(t, rec.Body.Bytes(), &ev)
	testdb.Require(t, ev.Kind == "meal_amendment" && ev.Status == "draft", "event %+v", ev)

	rec = a.do("bob", "POST", "/v1/diet/foods/"+id+"/reapply", "")
	testdb.Require(t, rec.Code == http.StatusNotFound, "other user reapply = %d", rec.Code)
}

func TestDietAPI_TargetPutNull(t *testing.T) {
	a := newAPI(t)
	rec := a.do("alice", "PUT", "/v1/diet/targets/sodium", `{"min":null,"max":"2300"}`)
	testdb.Require(t, rec.Code == http.StatusOK, "put = %d %s", rec.Code, rec.Body)
	rec = a.do("alice", "GET", "/v1/diet/targets", "")
	var list struct {
		Targets []map[string]any `json:"targets"`
	}
	decode(t, rec.Body.Bytes(), &list)
	testdb.Require(t, len(list.Targets) == 1 && list.Targets[0]["nutrient"] == "sodium" &&
		list.Targets[0]["min"] == nil && list.Targets[0]["max"] == "2300", "targets %s", rec.Body)

	rec = a.do("alice", "PUT", "/v1/diet/targets/sodium", `{"min":null,"max":null}`)
	testdb.Require(t, rec.Code == http.StatusOK, "put null = %d %s", rec.Code, rec.Body)
	rec = a.do("alice", "GET", "/v1/diet/targets", "")
	testdb.Require(t, rec.Body.String() == "{\"targets\":[]}\n", "targets %s", rec.Body)

	rec = a.do("alice", "PUT", "/v1/diet/targets/water", `{"min":"1","max":null}`)
	testdb.Require(t, rec.Code == http.StatusBadRequest && jsonField(rec.Body.Bytes()) == "nutrient", "bad nutrient %d %s", rec.Code, rec.Body)
}

func TestDietAPI_MealsAndDraftSummary(t *testing.T) {
	a := newAPI(t)
	meal := `{"kind":"meal","occurred_on":"2026-11-26","payload":{"diet":{"entries":[{"eaten_at":"2026-11-26T08:00:00+08:00","name":"早餐","nutrients":{"energy":"300"},"source":"estimate"}]}}}`
	a.create("alice", "/v1/events", meal)

	rec := a.do("alice", "GET", "/v1/diet/meals?from=2026-11-26&to=2026-11-26", "")
	testdb.Require(t, rec.Code == http.StatusOK && rec.Body.String() == "{\"entries\":[]}\n", "no drafts %d %s", rec.Code, rec.Body)
	for _, v := range []string{"true", "1"} {
		rec = a.do("alice", "GET", "/v1/diet/meals?from=2026-11-26&to=2026-11-26&include_drafts="+v, "")
		var list struct {
			Entries []map[string]any `json:"entries"`
		}
		decode(t, rec.Body.Bytes(), &list)
		testdb.Require(t, len(list.Entries) == 1, "include_drafts=%s: %s", v, rec.Body)
		e := list.Entries[0]
		testdb.Require(t, e["eaten_at"] == "2026-11-26T08:00:00+08:00" && e["eaten_on"] == "2026-11-26" &&
			e["nutrients"].(map[string]any)["energy"] == "300", "entry %v", e)
	}
	rec = a.do("alice", "GET", "/v1/diet/meals?from=2026-11-26&to=2026-11-26&include_drafts=maybe", "")
	testdb.Require(t, rec.Code == http.StatusBadRequest && jsonField(rec.Body.Bytes()) == "include_drafts", "bad bool %d %s", rec.Code, rec.Body)
	rec = a.do("alice", "GET", "/v1/diet/meals?to=2026-11-26", "")
	testdb.Require(t, rec.Code == http.StatusBadRequest && jsonField(rec.Body.Bytes()) == "from", "missing from %d %s", rec.Code, rec.Body)
	rec = a.do("alice", "GET", "/v1/diet/meals?from=2025-01-01&to=2026-11-26", "")
	testdb.Require(t, rec.Code == http.StatusBadRequest && jsonField(rec.Body.Bytes()) == "to", "too long %d %s", rec.Code, rec.Body)

	rec = a.do("alice", "GET", "/v1/diet/drafts/summary", "")
	testdb.Require(t, rec.Code == http.StatusOK && rec.Body.String() == "{\"count\":1,\"energy\":\"300\"}\n", "summary %s", rec.Body)
}

func TestNutritionAPI_BadPeriod(t *testing.T) {
	a := newAPI(t)
	for _, q := range []string{"period=year", ""} {
		rec := a.do("alice", "GET", "/v1/nutrition/summary?from=2026-11-01&to=2026-11-07&"+q, "")
		testdb.Require(t, rec.Code == http.StatusBadRequest && jsonField(rec.Body.Bytes()) == "period", "%q = %d %s", q, rec.Code, rec.Body)
	}
	rec := a.do("alice", "GET", "/v1/nutrition/summary?from=2026-11-01&to=2026-11-07&period=week", "")
	testdb.Require(t, rec.Code == http.StatusOK, "week = %d %s", rec.Code, rec.Body)
}

func TestDietAPI_OtherUserFood404(t *testing.T) {
	a := newAPI(t)
	id := a.create("alice", "/v1/diet/foods", dietFoodBody)
	for _, c := range []struct{ method, path, body string }{
		{"GET", "/v1/diet/foods/" + id, ""},
		{"PUT", "/v1/diet/foods/" + id, dietFoodBody},
		{"POST", "/v1/diet/foods/" + id + "/archive", ""},
		{"GET", "/v1/diet/foods/" + id + "/usage", ""},
	} {
		rec := a.do("bob", c.method, c.path, c.body)
		testdb.Require(t, rec.Code == http.StatusNotFound, "%s %s = %d %s", c.method, c.path, rec.Code, rec.Body)
	}
}

func TestDietAPI_TargetPutStrict(t *testing.T) {
	a := newAPI(t)
	for _, c := range []struct{ body, field string }{
		{`{"min":"1"}`, "max"},
		{`{"max":"1"}`, "min"},
		{`{"min":null,"max":"1","extra":1}`, "extra"},
		{`{"min":null,"max":"1"} {}`, "body"},
		{`{"min":1,"max":null}`, "min"},
		{`{"min":"abc","max":null}`, "min"},
	} {
		rec := a.do("alice", "PUT", "/v1/diet/targets/sodium", c.body)
		testdb.Require(t, rec.Code == http.StatusBadRequest && jsonField(rec.Body.Bytes()) == c.field, "%s = %d %s", c.body, rec.Code, rec.Body)
	}
}

func TestDietAPI_FoodUnarchive(t *testing.T) {
	a := newAPI(t)
	id := a.create("alice", "/v1/diet/foods", dietFoodBody)
	active := a.create("alice", "/v1/diet/foods", `{"kind":"packaged","name":"燕麥片","base_amount":"100","base_unit":"g","source":"user"}`)
	rec := a.do("alice", "POST", "/v1/diet/foods/"+id+"/archive", "")
	testdb.Require(t, rec.Code == http.StatusNoContent, "archive = %d %s", rec.Code, rec.Body)

	var list struct {
		Foods []struct{ ID, Status string } `json:"foods"`
	}
	rec = a.do("alice", "GET", "/v1/diet/foods?archived=1", "")
	decode(t, rec.Body.Bytes(), &list)
	testdb.Require(t, rec.Code == http.StatusOK && len(list.Foods) == 1 && list.Foods[0].ID == id && list.Foods[0].Status == "archived", "archived list %s", rec.Body)
	rec = a.do("alice", "GET", "/v1/diet/foods", "")
	decode(t, rec.Body.Bytes(), &list)
	testdb.Require(t, len(list.Foods) == 1 && list.Foods[0].ID == active, "active list %s", rec.Body)

	rec = a.do("alice", "POST", "/v1/diet/foods/"+id+"/unarchive", "")
	testdb.Require(t, rec.Code == http.StatusNoContent, "unarchive = %d %s", rec.Code, rec.Body)
	rec = a.do("alice", "GET", "/v1/diet/foods?archived=1", "")
	testdb.Require(t, rec.Body.String() == "{\"foods\":[],\"has_more\":false}\n", "archived after unarchive %s", rec.Body)
	rec = a.do("alice", "GET", "/v1/diet/foods?q=燕麥奶", "")
	decode(t, rec.Body.Bytes(), &list)
	testdb.Require(t, len(list.Foods) == 1 && list.Foods[0].ID == id, "searchable after unarchive %s", rec.Body)

	rec = a.do("alice", "POST", "/v1/diet/foods/"+uuid.NewString()+"/unarchive", "")
	testdb.Require(t, rec.Code == http.StatusNotFound, "missing = %d %s", rec.Code, rec.Body)
	rec = a.do("bob", "POST", "/v1/diet/foods/"+id+"/unarchive", "")
	testdb.Require(t, rec.Code == http.StatusNotFound, "other user = %d %s", rec.Code, rec.Body)
	rec = a.do("alice", "GET", "/v1/diet/foods?archived=yes", "")
	testdb.Require(t, rec.Code == http.StatusBadRequest, "bad archived = %d %s", rec.Code, rec.Body)
}

func TestDietAPI_FoodDelete(t *testing.T) {
	a := newAPI(t)
	id := a.create("alice", "/v1/diet/foods", dietFoodBody)
	rec := a.do("bob", "DELETE", "/v1/diet/foods/"+id, "")
	testdb.Require(t, rec.Code == http.StatusNotFound, "other user = %d %s", rec.Code, rec.Body)
	rec = a.do("alice", "DELETE", "/v1/diet/foods/"+id, "")
	testdb.Require(t, rec.Code == http.StatusNoContent, "delete = %d %s", rec.Code, rec.Body)
	rec = a.do("alice", "GET", "/v1/diet/foods/"+id, "")
	testdb.Require(t, rec.Code == http.StatusNotFound, "after delete = %d", rec.Code)
}

func TestDietAPI_FoodsPaging(t *testing.T) {
	a := newAPI(t)
	a.create("alice", "/v1/diet/foods", dietFoodBody)
	rec := a.do("alice", "GET", "/v1/diet/foods?q=燕麥&limit=1", "")
	testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), `"has_more":false`), "paging %d %s", rec.Code, rec.Body)
	for _, bad := range []string{"-1", "x"} {
		rec = a.do("alice", "GET", "/v1/diet/foods?q=燕麥&offset="+bad, "")
		testdb.Require(t, rec.Code == http.StatusBadRequest && jsonField(rec.Body.Bytes()) == "offset", "offset %s = %d %s", bad, rec.Code, rec.Body)
	}
}
