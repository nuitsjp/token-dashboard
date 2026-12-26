package tokscale

import "testing"

func TestParseGraphUnevenDays(t *testing.T) {
	data := []byte(`{"contributions":[
		{"date":"a","clients":[{"client":"1"},{"client":"2"},{"client":"3"}]},
		{"date":"b","clients":[{"client":"4"}]},
		{"date":"c"},
		{"d\u0061te":"d","clients":[{"client":"5"}]}
	]}`)
	g, err := ParseGraph(data)
	if err != nil {
		t.Fatal(err)
	}
	days := g.Contributions
	if len(days) != 4 || len(days[0].Clients) != 3 || days[0].Clients[1].Client != "2" ||
		days[1].Clients[0].Client != "4" || len(days[2].Clients) != 0 || days[3].Date != "d" || days[3].Clients[0].Client != "5" {
		t.Fatalf("client lists corrupted: %+v", days)
	}
}
