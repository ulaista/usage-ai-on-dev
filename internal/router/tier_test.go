package router

import (
	"context"
	"testing"
)

func TestTaskTierExamples(t *testing.T) {
	cases := []struct {
		task      string
		in        TierInput
		tier      string
		sensitive bool
	}{
		// S: typo, text, style, one value.
		{"поправить опечатку в кнопке оформления заказа", TierInput{}, TierS, false},
		{"fix typo in the checkout button", TierInput{}, TierS, false},
		{"поменять текст ошибки на странице корзины", TierInput{}, TierS, false},
		{"update the docs for the CI pipeline", TierInput{}, TierS, false},
		{"title of checkout page", TierInput{}, TierS, false},
		{"сделать кнопку синей и увеличить отступ", TierInput{}, TierS, false},
		{"выровнять заголовок по центру", TierInput{}, TierS, false},
		{"change the tooltip wording on the cart", TierInput{}, TierS, false},
		{"увеличить таймаут запроса до 30 секунд", TierInput{}, TierS, false},
		{"update README with the new command", TierInput{}, TierS, false},
		// M: ordinary work in one session.
		{"добавить фильтр по дате в список заказов", TierInput{}, TierM, false},
		{"fix the bug where the cart total is wrong", TierInput{}, TierM, false},
		{"кнопка оформления заказа не работает на iOS", TierInput{}, TierM, false},
		{"add a courier search endpoint", TierInput{}, TierM, false},
		// A small word does not make logic small.
		{"add comments feature with DB storage and API", TierInput{}, TierM, false},
		{"implement comments API endpoint", TierInput{}, TierM, false},
		{"implement text offset calculation", TierInput{}, TierM, false},
		{"ускорить загрузку меню за счет кеша", TierInput{}, TierM, false},
		{"update release notes", TierInput{}, TierM, false},
		// An empty known diff (brain_route before the change) says nothing.
		{"implement order flow with 5 endpoints", TierInput{DiffKnown: true}, TierM, false},
		// L: schema, migrations, public API, architecture, several sessions.
		{"добавить таблицу курьеров и миграцию", TierInput{}, TierL, false},
		{"изменить схему БД для заказов", TierInput{}, TierL, false},
		{"redesign the architecture of the notification service", TierInput{}, TierL, false},
		{"breaking change in the public API of orders", TierInput{}, TierL, false},
		{"переписать модуль доставки за несколько сессий", TierInput{}, TierL, false},
		// Sensitive: at least M, whatever the wording.
		{"добавить скидку на доставку", TierInput{}, TierM, true},
		{"поправить опечатку в цене доставки", TierInput{}, TierM, true},
		{"fix typo on the login page", TierInput{}, TierM, true},
		{"обновить Dockerfile для деплоя", TierInput{}, TierM, true},
		{"migrate payments to Stripe", TierInput{}, TierL, true},
		{"Добавить платную подписку для ресторанов", TierInput{}, TierM, true},
		{"перевод средств между счетами пользователей", TierInput{}, TierM, true},
		{"добавить проверку подписи вебхука Telegram", TierInput{}, TierM, true},
		{"добавить заголовки CORS", TierInput{}, TierM, true},
		{"проверка initData в мини-аппе", TierInput{}, TierM, true},
		{"исправить токен бота", TierInput{}, TierM, true},
		{"rotate the bot token", TierInput{}, TierM, true},
		{"интеграция с Payme и Click", TierInput{}, TierM, true},
		{"сделать кнопку оплачено в админке", TierInput{}, TierM, true},
		{"сделать прайс-лист меню", TierInput{}, TierM, true},
		{"страница входа и регистрации", TierInput{}, TierM, true},
		{"добавить роль админа и права", TierInput{}, TierM, true},
		{"change the session cookie flags", TierInput{}, TierM, true},
		{"удалить аккаунт пользователя", TierInput{}, TierM, true},
		{"store user phone numbers", TierInput{}, TierM, true},
		{"добавить хранение телефонов клиентов", TierInput{}, TierM, true},
		// Not sensitive: look-alike words.
		{"выровнять блок по центру экрана", TierInput{}, TierS, false},
		{"поправить подпись автора статьи", TierInput{}, TierS, false},
		// The diff, once known, overrides the wording.
		{"поправить опечатку", TierInput{DiffKnown: true, DiffLines: 2, ChangedFiles: []string{"web/checkout.html"}}, TierS, false},
		{"поправить опечатку", TierInput{DiffKnown: true, DiffLines: 40, ChangedFiles: []string{"a.js", "b.js"}}, TierM, false},
		{"small cleanup", TierInput{DiffKnown: true, DiffLines: 60, ChangedFiles: []string{"a.go", "b.go", "c.go"}}, TierL, false},
		{"small cleanup", TierInput{DiffKnown: true, DiffLines: 60, ChangedFiles: []string{"a.go", "README.md", "docs/x.md", "logo.svg"}}, TierM, false},
		{"tweak", TierInput{DiffKnown: true, DiffLines: 3, ChangedFiles: []string{"server/auth.js"}}, TierM, true},
	}
	for _, c := range cases {
		tier, reason, sensitive := TaskTier(c.task, Classify(c.task, ""), c.in)
		if tier != c.tier || (sensitive != "") != c.sensitive {
			t.Errorf("%q: tier %s (%s), sensitive %q; want %s, sensitive %v", c.task, tier, reason, sensitive, c.tier, c.sensitive)
		}
		if reason == "" {
			t.Errorf("%q: empty tier reason", c.task)
		}
	}
}

// The reported case: a typo in a brownfield project before discovery went to
// risk=medium, review=strong, require_strong_review=true.
func TestBrownfieldTypoIsNotEscalated(t *testing.T) {
	d, err := (Router{DisableLocal: true}).Decide(context.Background(), Request{Task: "поправить опечатку в кнопке оформления заказа", ProjectMode: "existing", DiscoveryReady: false})
	if err != nil {
		t.Fatal(err)
	}
	if d.Route != "strong" || !d.HardGate || !d.DiscoveryRequired {
		t.Fatalf("discovery must still keep local AI away: %#v", d)
	}
	if d.Risk != "low" || d.RequireStrongReview || d.Tier != TierS || d.Review != ReviewSkip {
		t.Fatalf("typo escalated: risk=%s require_strong=%v tier=%s review=%s (%s)", d.Risk, d.RequireStrongReview, d.Tier, d.Review, d.ReviewReason)
	}
	// A hard-risk task in the same project keeps its strong review.
	d, _ = (Router{DisableLocal: true}).Decide(context.Background(), Request{Task: "add a database migration for couriers", ProjectMode: "existing"})
	if d.Risk != "high" || !d.RequireStrongReview || d.Review != ReviewStrong || d.Tier != TierL {
		t.Fatalf("migration: %#v", d)
	}
	// Russian wording reaches the same hard-risk class.
	d, _ = (Router{DisableLocal: true}).Decide(context.Background(), Request{Task: "добавить таблицу курьеров и миграцию", ProjectMode: "existing"})
	if d.TaskType != "migration" || d.Risk != "high" || d.Review != ReviewStrong || d.Tier != TierL {
		t.Fatalf("миграция: %#v", d)
	}
	// A sensitive task gets strong review even before the diff is known.
	d, _ = (Router{DisableLocal: true}).Decide(context.Background(), Request{Task: "добавить скидку на доставку", ProjectMode: "existing"})
	if d.Review != ReviewStrong || d.Tier != TierM || d.Sensitive == "" || !d.RequireStrongReview {
		t.Fatalf("discount: %#v", d)
	}
}
