package repomap

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const orderJS = `const db = require('./db')
const ROOT = __dirname

function createOrder(cart, opts) {
  const a = cart.items
  const b = a.map(x => x.price)
  const c = b.reduce((s, v) => s + v, 0)
  function inner() {}
  return c
}

const priceDelivery = (zone) => zone.fee
export const MAX_ITEMS = 50
export default class OrderError extends Error {}
export interface OrderInput { id: string }
module.exports = { createOrder, priceDelivery, legacy: createOrder }
`

func TestJSSignaturesAreTopLevelOnly(t *testing.T) {
	got, _ := analyzeJS(orderJS)
	want := []string{"class OrderError", "const MAX_ITEMS", "export legacy", "function createOrder", "function priceDelivery", "interface OrderInput"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("signatures:\n got %v\nwant %v", got, want)
	}
}

func TestQueryTermsTranslateRussianTask(t *testing.T) {
	terms := queryTerms("добавить скидку на доставку")
	joined := strings.Join(terms, " ")
	for _, want := range []string{"скидку", "discount", "доставку", "delivery"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("terms %v lack %q", terms, want)
		}
	}
	if strings.Contains(joined, "добавить") {
		t.Fatalf("stop word kept: %v", terms)
	}
}

func TestSplitIdentifier(t *testing.T) {
	got := splitIdentifier("deliveryFee_HTTPServer-v2")
	want := []string{"delivery", "Fee", "HTTP", "Server", "v2"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

// A dirty worktree full of unrelated changes must not push the task's files
// out of the map.
func TestRelevanceBeatsUnrelatedChangedFiles(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init")
	git(t, root, "config", "user.email", "brain@example.test")
	git(t, root, "config", "user.name", "Project Brain")
	write(t, filepath.Join(root, "server", "delivery.js"), "function deliveryFee(zone) { return zone.fee }\nmodule.exports = { deliveryFee }\n")
	write(t, filepath.Join(root, "server", "checkout.js"), "const { deliveryFee } = require('./delivery')\nfunction total(cart) { return cart.sum + deliveryFee(cart.zone) }\nmodule.exports = { total }\n")
	write(t, filepath.Join(root, "server", "panel.js"), "function renderPanel() {}\nmodule.exports = { renderPanel }\n")
	write(t, filepath.Join(root, "server", "i18n.js"), "const t = { hello: 'привет' }\nmodule.exports = { t }\n")
	git(t, root, "add", ".")
	git(t, root, "commit", "-m", "initial")
	write(t, filepath.Join(root, "server", "panel.js"), "function renderPanel() { return 1 }\nmodule.exports = { renderPanel }\n")
	write(t, filepath.Join(root, "server", "i18n.js"), "const t = { hello: 'привет', bye: 'пока' }\nmodule.exports = { t }\n")

	result, err := (Builder{Root: root}).Build(context.Background(), Request{
		Task:         "добавить скидку на доставку",
		ChangedFiles: []string{"server/panel.js", "server/i18n.js"},
		TokenBudget:  2000,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Entries) < 3 || result.Entries[0].Path != "server/delivery.js" {
		t.Fatalf("expected the delivery file first, got %#v", result.Entries)
	}
	rank := map[string]int{}
	for i, e := range result.Entries {
		rank[e.Path] = i
	}
	if rank["server/checkout.js"] > rank["server/panel.js"] {
		t.Fatalf("relevant dependent ranked below an unrelated changed file: %#v", result.Entries)
	}
}
