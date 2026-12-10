package router

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode"
)

// Task tiers tell the orchestrator how much machinery a task deserves. They
// match the S/M/L categories of the global agent rules:
//
//	S — a typo, text, style, one value; ≤1 file and ~20 lines. No developer
//	    flow, no roles: do it, run the project's tests.
//	M — 2–3 files or logic within one session. brain_context with the small
//	    role budget; roles only when their own rules say so.
//	L — DB schema, migrations, public API, architecture, several sessions,
//	    3+ files with logic. Full developer flow, planner, then review.
//
// Sensitive work (auth, payments, prices, security, personal data, deploy) is
// at least M and always gets a strong review, however small the diff.
const (
	TierS = "S"
	TierM = "M"
	TierL = "L"
)

// Diff thresholds for the tier, in changed lines and files with logic.
const (
	tierSmallLines = 20
	tierSmallFiles = 1
	tierLargeFiles = 3
	tierLargeLines = largeLines
)

// keywordSet matches whole words of a task: an entry ending in "*" is a word
// prefix (a Russian stem or an English word family), any other entry must be
// the whole word. Entries with a space are phrases matched against the
// normalized task text, with the same rule for their last word.
type keywordSet []string

func (k keywordSet) match(words []string, text string) string {
	padded := " " + text + " "
	for _, entry := range k {
		if strings.Contains(entry, " ") {
			phrase := strings.TrimSuffix(entry, "*")
			if strings.HasSuffix(entry, "*") {
				if strings.Contains(padded, " "+phrase) {
					return phrase
				}
			} else if strings.Contains(padded, " "+phrase+" ") {
				return phrase
			}
			continue
		}
		prefix := strings.HasSuffix(entry, "*")
		stem := strings.TrimSuffix(entry, "*")
		for _, w := range words {
			if w == stem || (prefix && strings.HasPrefix(w, stem)) {
				return w
			}
		}
	}
	return ""
}

// smallSignals mark S tasks: text, copy, style and single values. Ambiguous
// words are listed in exact forms: "подпись" (caption) but not "подписка"
// (subscription), "перевод текста" but not "перевод средств".
var smallSignals = keywordSet{
	"опечат*", "орфограф*", "пунктуац*", "текст*", "надпис*", "подпись", "подписи", "подписью", "формулировк*", "плейсхолдер*",
	"заголовок", "заголовка", "заголовку", "заголовком", "заголовке",
	"перевод текста", "перевод строк*", "переводы", "локализац*", "i18n",
	"стил*", "цвет*", "отступ*", "шрифт*", "выравн*", "выровн*", "иконк*", "css",
	"коммент*", "документац*", "readme", "changelog", "значени*", "констант*", "таймаут*", "версию",
	"typo*", "misspell*", "spelling", "wording", "label*", "placeholder*", "heading*", "title", "caption*", "tooltip*", "translation*",
	"style*", "styling", "color*", "colour*", "padding", "margin*", "font*", "align*", "icon*",
	"comment*", "docs", "documentation", "timeout", "constant*", "bump",
	"button text", "text of", "rename label",
}

// notSmallSignals veto S: the task builds logic, an API, storage or a check,
// whatever small word it also contains ("comments API", "проверка подписи").
var notSmallSignals = keywordSet{
	"feature*", "endpoint*", "api", "storage", "store", "db", "бд", "database", "базу", "базе", "базы",
	"интеграц*", "integrat*", "функционал*", "логик*", "logic", "проверк*", "валидац*", "validat*", "verif*",
	"webhook*", "вебхук*", "implement*", "реализ*", "http", "header*", "cors", "headers",
	"сервис*", "service*", "handler*", "обработчик*", "модел*", "model*", "таблиц*", "table*",
}

// largeSignals mark L tasks: schema, migrations, public API, architecture,
// work spanning sessions.
var largeSignals = keywordSet{
	"миграц*", "архитектур*", "переархитект*", "монолит*", "микросервис*",
	"схема бд", "схему бд", "схемы бд", "схеме бд", "схема базы", "схему базы", "структуру бд", "структура бд",
	"публичный api", "публичного api", "публичное api", "публичном api", "публичным api", "обратной совместим*", "обратная совместим*", "обратную совместим*",
	"несколько сессий", "нескольких сессий", "многоэтапн*",
	"migration*", "migrate", "schema", "architecture", "architectural", "microservice*", "monolith",
	"public api", "breaking change*", "breaking api", "backward compatib*", "backwards compatib*",
	"multi-session", "several sessions", "multiple sessions", "multi-step rewrite", "rewrite the",
}

// sensitiveSignals mark work that must be reviewed strongly whatever its size.
// Words that are ordinary in Project Brain's own tasks ("токены контекста",
// "роли", "сессии") are only listed in phrases that make them sensitive.
var sensitiveSignals = keywordSet{
	// auth and security
	"авториз*", "аутентиф*", "логин*", "парол*", "безопасн*", "уязвим*", "шифрован*", "доступ к", "доступа к", "прав доступа", "права доступа",
	"страница входа", "страницу входа", "странице входа", "форма входа", "форму входа", "вход в аккаунт", "вход в систему", "вход через", "регистрац*", "initdata", "init data", "токен бота", "токена бота", "токен доступа", "токены доступа", "секрет*",
	"роль пользоват*", "роли пользоват*", "роль админ*", "роли админ*", "права админ*", "прав админ*", "права пользоват*", "cookie*", "куки", "сессия пользоват*", "сессию пользоват*", "сессии пользоват*",
	"auth", "authentication", "authorization", "authorize*", "login*", "logout", "signup", "sign-up", "signin", "sign-in", "password*", "credential*", "oauth", "jwt", "csrf", "xss", "cors", "sql injection", "security", "vulnerab*", "encrypt*", "permission*", "secret*",
	"проверку подписи", "проверка подписи", "проверки подписи", "signature*", "bot token", "api token", "api key", "access token", "refresh token", "session token", "user role*", "admin role*", "admin rights", "rbac",
	// payments and prices
	"оплат*", "оплач*", "платеж*", "платн*", "биллинг*", "деньг*", "денег", "возврат денег", "перевод средств", "перевод денег", "скидк*", "промокод*", "тариф*", "стоимост*", "ценник*", "ценообраз*", "прайс*", "подписк*",
	"цена", "цены", "цене", "цену", "ценой", "цен", "ценам", "ценами", "ценах",
	"счет на оплату", "счета на оплату", "выставить счет", "счет пользоват*", "счета пользоват*", "счетами пользоват*", "баланс", "баланса", "балансе", "балансу", "кассу", "касса", "кассы", "эквайринг*", "чек", "чеки", "чека", "чеков",
	"payme", "uzum", "click.uz", "click uz", "кликом оплат*",
	"payment*", "paid", "billing", "invoice*", "refund*", "price*", "pricing", "discount*", "promo*", "coupon*", "stripe", "tariff*", "subscription*", "money", "transfer funds", "balance",
	// personal data
	"персональн*", "пдн", "бэкап*", "резервную копи*", "резервной копи*", "резервные копи*", "резервное копир*", "удалить данные", "удаление данных", "удалить пользовател*", "удалить аккаунт*", "удаление аккаунт*", "аккаунт*",
	"номер телефона", "номера телефонов", "номеров телефонов", "телефоны клиентов", "телефонов клиентов", "телефоны пользоват*", "телефонов пользоват*",
	"personal data", "pii", "gdpr", "backup*", "delete data", "delete user*", "delete account*", "user account*", "phone number*", "drop table", "truncate",
	// deploy
	"деплой*", "задеплоить", "выкат*", "продакшн*", "продакшен*", "прод",
	"deploy*", "production", "prod", "release to prod*", "dockerfile", "docker-compose", "nginx", "github actions", "ci config", "ci workflow", "ci/cd",
}

func taskWords(task string) ([]string, string) {
	lower := strings.ReplaceAll(strings.ToLower(task), "ё", "е")
	words := strings.FieldsFunc(lower, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_' })
	return words, strings.Join(words, " ")
}

// TierInput is what the tier depends on besides the task text.
type TierInput struct {
	DiffKnown    bool
	DiffLines    int
	ChangedFiles []string
}

// TaskTier classifies a task as S, M or L from its text and, when known, its
// diff. sensitive is non-empty when the task touches auth, payments, prices,
// security, personal data or deploy: the tier is then at least M and the
// review must be strong.
func TaskTier(task, taskType string, in TierInput) (tier, reason, sensitive string) {
	words, text := taskWords(task)
	if in.DiffKnown && in.DiffLines == 0 && len(in.ChangedFiles) == 0 {
		// Nothing changed yet (brain_route at the start of a task): the size
		// says nothing, so classify by the text.
		in.DiffKnown = false
	}
	if hit := sensitiveSignals.match(words, text); hit != "" {
		sensitive = hit
	}
	if path := firstSensitivePath(in.ChangedFiles); path != "" && sensitive == "" {
		sensitive = path
	}
	large := largeSignals.match(words, text)
	if large == "" {
		switch taskType {
		case "migration", "breaking-api", "architecture":
			large = taskType
		}
	}
	small := smallSignals.match(words, text)
	if small != "" {
		if veto := notSmallSignals.match(words, text); veto != "" {
			small = ""
		}
	}

	switch {
	case large != "":
		tier, reason = TierL, "task mentions "+large
	case in.DiffKnown && countLogicFiles(in.ChangedFiles) >= tierLargeFiles:
		tier, reason = TierL, fmt.Sprintf("diff touches %d files with logic", countLogicFiles(in.ChangedFiles))
	case in.DiffKnown && in.DiffLines > tierLargeLines:
		tier, reason = TierL, fmt.Sprintf("large diff: %d lines", in.DiffLines)
	case in.DiffKnown && len(in.ChangedFiles) <= tierSmallFiles && in.DiffLines <= tierSmallLines:
		tier, reason = TierS, fmt.Sprintf("small diff: %d lines in %d files", in.DiffLines, len(in.ChangedFiles))
	case in.DiffKnown:
		tier, reason = TierM, fmt.Sprintf("%d lines in %d files", in.DiffLines, len(in.ChangedFiles))
	case small != "" && (taskType != "bugfix" || smallOnlyBugfix(words, text)):
		tier, reason = TierS, "small edit: "+small
	default:
		tier, reason = TierM, "ordinary change within one session"
	}
	if sensitive != "" && tier == TierS {
		tier, reason = TierM, "sensitive work ("+sensitive+") is at least M"
	} else if sensitive != "" {
		reason += "; sensitive: " + sensitive
	}
	return tier, reason, sensitive
}

// smallOnlyBugfix keeps "fix a typo" small while "fix the checkout bug" is M:
// a bugfix is small only when its object is itself a small signal (typo,
// text, style).
func smallOnlyBugfix(words []string, text string) bool {
	if strings.Contains(" "+text+" ", " не работает") {
		return false
	}
	for _, w := range words {
		// "ошибк" is left out on purpose: "текст ошибки" (error message text)
		// is a small edit.
		for _, stem := range []string{"баг", "bug", "crash", "падает", "падени", "сломал", "broken"} {
			if strings.HasPrefix(w, stem) {
				return false
			}
		}
	}
	return true
}

func countLogicFiles(files []string) int {
	n := 0
	for _, f := range files {
		ext := strings.ToLower(filepath.Ext(f))
		if docExtensions[ext] || assetExtensions[ext] {
			continue
		}
		n++
	}
	return n
}

var assetExtensions = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".svg": true, ".webp": true, ".ico": true, ".css": true, ".scss": true, ".less": true}

func firstSensitivePath(files []string) string {
	for _, f := range files {
		if sensitivePath.MatchString(filepath.ToSlash(f)) {
			return f
		}
	}
	return ""
}
