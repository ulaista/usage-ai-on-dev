package repomap

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// Task relevance: what makes a file worth showing for a task. A file scores
// when task terms appear in its path, its top-level symbols, or the words its
// code and strings use. Terms come from the task in any script; common Russian
// developer words also bring their English code equivalents, because tasks are
// often written in Russian while identifiers are English.

// Seed weights. Task relevance dominates; a changed file without any relevance
// to the task only gets a small boost, so a dirty worktree no longer decides
// what the context shows.
const (
	weightPath          = 5.0
	weightSymbol        = 3.0
	weightVocab         = 1.0
	weightSemantic      = 6.0
	weightChanged       = 1.5
	weightChangedAndHit = 3.0
	maxVocabWords       = 160
	minVocabWordRunes   = 4
)

var stopWords = map[string]bool{
	// English
	"the": true, "and": true, "for": true, "with": true, "from": true, "into": true, "this": true, "that": true,
	"update": true, "implement": true, "add": true, "fix": true, "new": true, "make": true, "use": true, "should": true,
	"when": true, "then": true, "also": true, "need": true, "change": true, "support": true, "feature": true, "bug": true,
	// Russian
	"добавить": true, "сделать": true, "нужно": true, "надо": true, "чтобы": true, "когда": true, "если": true, "для": true,
	"при": true, "что": true, "как": true, "это": true, "или": true, "все": true, "всё": true, "его": true, "она": true,
	"они": true, "так": true, "уже": true, "еще": true, "ещё": true, "был": true, "было": true, "будет": true, "есть": true,
	"починить": true, "исправить": true, "поправить": true, "изменить": true, "убрать": true, "новый": true, "новую": true,
	"новое": true, "кнопку": false,
}

// glossary maps Russian word stems to the English words code usually uses.
var glossary = []struct {
	stem  string
	words []string
}{
	{"скидк", []string{"discount", "promo"}}, {"промокод", []string{"promo", "coupon"}}, {"доставк", []string{"delivery"}},
	{"достав", []string{"delivery"}}, {"заказ", []string{"order"}}, {"корзин", []string{"cart"}}, {"оплат", []string{"payment", "pay"}},
	{"платеж", []string{"payment"}}, {"платёж", []string{"payment"}}, {"меню", []string{"menu"}}, {"курьер", []string{"courier"}},
	{"бот", []string{"bot"}}, {"пользовател", []string{"user"}}, {"клиент", []string{"client", "customer"}},
	{"покупател", []string{"customer"}}, {"тест", []string{"test"}}, {"авториз", []string{"auth", "login"}},
	{"вход", []string{"login"}}, {"панел", []string{"panel"}}, {"филиал", []string{"branch"}}, {"язык", []string{"lang", "i18n"}},
	{"перевод", []string{"i18n", "translation"}}, {"цен", []string{"price"}}, {"стоимост", []string{"price", "cost"}},
	{"товар", []string{"product", "item"}}, {"позиц", []string{"item"}}, {"категор", []string{"category"}},
	{"аналитик", []string{"analytics"}}, {"статистик", []string{"stats", "analytics"}}, {"отчет", []string{"report"}},
	{"отчёт", []string{"report"}}, {"уведомл", []string{"notification", "notify"}}, {"настройк", []string{"settings", "config"}},
	{"конфиг", []string{"config"}}, {"рол", []string{"role"}}, {"ревью", []string{"review"}}, {"ревьюер", []string{"reviewer"}},
	{"контекст", []string{"context"}}, {"телеметр", []string{"telemetry"}}, {"маршрут", []string{"route"}}, {"кэш", []string{"cache"}},
	{"кеш", []string{"cache"}}, {"поиск", []string{"search"}}, {"адрес", []string{"address"}}, {"телефон", []string{"phone"}},
	{"звонк", []string{"phone", "call"}}, {"фото", []string{"photo", "image"}}, {"изображ", []string{"image"}},
	{"картинк", []string{"image"}}, {"стоп-лист", []string{"stop"}}, {"график", []string{"schedule", "hours"}},
	{"расписан", []string{"schedule"}}, {"сотрудник", []string{"staff"}}, {"персонал", []string{"staff"}},
	{"админ", []string{"admin"}}, {"рейтинг", []string{"rating"}}, {"отзыв", []string{"review", "rating"}},
	{"баз", []string{"db", "database"}}, {"миграц", []string{"migration"}}, {"схем", []string{"schema"}},
	{"сесси", []string{"session"}}, {"токен", []string{"token"}}, {"деплой", []string{"deploy"}}, {"сборк", []string{"build"}},
	{"ошибк", []string{"error"}}, {"лог", []string{"log"}}, {"кнопк", []string{"button"}}, {"экран", []string{"screen"}},
	{"форм", []string{"form"}}, {"страниц", []string{"page"}}, {"витрин", []string{"storefront", "shop"}},
	{"магазин", []string{"shop", "store"}}, {"ресторан", []string{"restaurant", "org"}}, {"организац", []string{"org"}},
	{"повтор", []string{"repeat"}}, {"истори", []string{"history"}}, {"агент", []string{"agent"}}, {"зависим", []string{"dependency"}},
	{"граф", []string{"graph"}}, {"символ", []string{"symbol"}}, {"бюджет", []string{"budget"}}, {"токенов", []string{"token"}},
	{"флаг", []string{"flag"}}, {"хук", []string{"hook"}}, {"запуск", []string{"run"}}, {"задач", []string{"task"}},
	{"намерен", []string{"intent"}}, {"интент", []string{"intent"}}, {"карт", []string{"map"}}, {"репозитор", []string{"repo"}},
}

var taskWordRE = regexp.MustCompile(`[\p{L}_][\p{L}\p{N}_-]*`)

// queryTerms extracts lower-cased task terms (any script) plus glossary
// translations of Russian terms; at most 16.
func queryTerms(task string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(term string) {
		if seen[term] || len(out) >= 16 {
			return
		}
		seen[term] = true
		out = append(out, term)
	}
	for _, raw := range taskWordRE.FindAllString(task, -1) {
		for _, part := range splitIdentifier(raw) {
			term := strings.ToLower(part)
			if len([]rune(term)) < 3 || stopWords[term] {
				continue
			}
			add(term)
			if isCyrillic(term) {
				for _, g := range glossary {
					if strings.HasPrefix(term, g.stem) {
						for _, w := range g.words {
							add(w)
						}
					}
				}
			}
		}
	}
	return out
}

func isCyrillic(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Cyrillic, r) {
			return true
		}
	}
	return false
}

// stem drops a short inflection ending so "discounts"/"скидку" match
// "discount"/"скидка".
func stem(term string) string {
	r := []rune(term)
	switch {
	case len(r) >= 7:
		return string(r[:len(r)-2])
	case len(r) >= 5:
		return string(r[:len(r)-1])
	default:
		return term
	}
}

// matchesWord reports whether a task term matches one identifier word.
func matchesWord(term, word string) bool {
	if term == word {
		return true
	}
	s := stem(term)
	return len([]rune(s)) >= 4 && strings.HasPrefix(word, s)
}

func anyWordMatches(term string, words []string) bool {
	for _, w := range words {
		if matchesWord(term, w) {
			return true
		}
	}
	return false
}

// splitIdentifier splits camelCase, PascalCase, snake_case and kebab-case.
func splitIdentifier(s string) []string {
	var parts []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			parts = append(parts, string(cur))
			cur = cur[:0]
		}
	}
	runes := []rune(s)
	for i, r := range runes {
		switch {
		case r == '_' || r == '-' || r == '.' || r == '/' || r == '$':
			flush()
		case unicode.IsUpper(r) && i > 0 && (unicode.IsLower(runes[i-1]) || (i+1 < len(runes) && unicode.IsLower(runes[i+1]) && unicode.IsUpper(runes[i-1]))):
			flush()
			cur = append(cur, r)
		default:
			cur = append(cur, r)
		}
	}
	flush()
	return parts
}

// identifierWords lower-cases and splits identifiers or paths into words.
func identifierWords(values ...string) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range values {
		for _, raw := range taskWordRE.FindAllString(v, -1) {
			for _, p := range splitIdentifier(raw) {
				w := strings.ToLower(p)
				if w != "" && !seen[w] {
					seen[w] = true
					out = append(out, w)
				}
			}
		}
	}
	return out
}

var vocabWordRE = regexp.MustCompile(`[\p{L}][\p{L}\p{N}]*`)

// vocabulary returns the most frequent words (identifier parts and words in
// strings and comments) of a file, used to match a task against code bodies.
func vocabulary(content string) []string {
	counts := map[string]int{}
	for _, raw := range vocabWordRE.FindAllString(content, -1) {
		for _, p := range splitIdentifier(raw) {
			w := strings.ToLower(p)
			if len([]rune(w)) < minVocabWordRunes || vocabNoise[w] {
				continue
			}
			counts[w]++
		}
	}
	words := make([]string, 0, len(counts))
	for w := range counts {
		words = append(words, w)
	}
	sort.Slice(words, func(i, j int) bool {
		if counts[words[i]] != counts[words[j]] {
			return counts[words[i]] > counts[words[j]]
		}
		return words[i] < words[j]
	})
	if len(words) > maxVocabWords {
		words = words[:maxVocabWords]
	}
	sort.Strings(words)
	return words
}

// vocabNoise are language keywords and ubiquitous words that say nothing about
// what a file is about.
var vocabNoise = map[string]bool{
	"const": true, "function": true, "return": true, "await": true, "async": true, "import": true, "export": true,
	"require": true, "default": true, "true": true, "false": true, "null": true, "undefined": true, "this": true,
	"string": true, "number": true, "object": true, "length": true, "type": true, "interface": true, "else": true,
	"func": true, "package": true, "struct": true, "error": false, "context": false, "self": true, "none": true,
	"from": true, "with": true, "class": true, "static": true, "public": true, "private": true, "void": true,
	"throw": true, "catch": true, "try": true, "case": true, "break": true, "switch": true, "while": true,
	"value": true, "data": true, "test": false, "args": true, "params": true, "options": true, "result": true,
}

// JavaScript/TypeScript symbols: only module-level declarations count. A
// declaration indented inside a function body (const a, const b ...) is local
// and is not a symbol of the file.
var (
	jsTopFunction   = regexp.MustCompile(`(?m)^(?:export\s+(?:default\s+)?)?(?:async\s+)?function\s*\*?\s*([A-Za-z_$][\w$]*)`)
	jsTopClass      = regexp.MustCompile(`(?m)^(?:export\s+(?:default\s+)?)?(?:abstract\s+)?class\s+([A-Za-z_$][\w$]*)`)
	jsExportedType  = regexp.MustCompile(`(?m)^export\s+(?:declare\s+)?(interface|type|enum)\s+([A-Za-z_$][\w$]*)`)
	jsExportedConst = regexp.MustCompile(`(?m)^export\s+(?:const|let|var)\s+([A-Za-z_$][\w$]*)`)
	jsTopArrow      = regexp.MustCompile(`(?m)^(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*(?::[^=\n]+)?=\s*(?:async\s+)?(?:function\b|\([^)\n]*\)\s*(?::[^=\n]+)?=>|[A-Za-z_$][\w$]*\s*=>)`)
	jsCommonExports = regexp.MustCompile(`(?m)^module\.exports\s*=\s*\{([^}]*)\}`)
	jsExportsAssign = regexp.MustCompile(`(?m)^(?:module\.)?exports\.([A-Za-z_$][\w$]*)\s*=`)
	jsExportList    = regexp.MustCompile(`(?m)^export\s*\{([^}]*)\}`)
	jsListName      = regexp.MustCompile(`([A-Za-z_$][\w$]*)\s*(?::\s*[A-Za-z_$][\w$]*)?\s*(?:,|$)`)
)

func jsSignatures(content string) []string {
	var out []string
	for _, m := range jsTopFunction.FindAllStringSubmatch(content, -1) {
		out = append(out, "function "+m[1])
	}
	for _, m := range jsTopArrow.FindAllStringSubmatch(content, -1) {
		out = append(out, "function "+m[1])
	}
	for _, m := range jsTopClass.FindAllStringSubmatch(content, -1) {
		out = append(out, "class "+m[1])
	}
	for _, m := range jsExportedType.FindAllStringSubmatch(content, -1) {
		out = append(out, m[1]+" "+m[2])
	}
	known := map[string]bool{}
	for _, s := range out {
		known[s[strings.LastIndex(s, " ")+1:]] = true
	}
	for _, m := range jsExportedConst.FindAllStringSubmatch(content, -1) {
		if !known[m[1]] {
			out = append(out, "const "+m[1])
			known[m[1]] = true
		}
	}
	exported := func(name string) {
		if name != "" && !known[name] {
			out = append(out, "export "+name)
			known[name] = true
		}
	}
	for _, m := range jsExportsAssign.FindAllStringSubmatch(content, -1) {
		exported(m[1])
	}
	for _, re := range []*regexp.Regexp{jsCommonExports, jsExportList} {
		for _, m := range re.FindAllStringSubmatch(content, -1) {
			for _, n := range jsListName.FindAllStringSubmatch(m[1], -1) {
				exported(n[1])
			}
		}
	}
	return uniqueSorted(out)
}
