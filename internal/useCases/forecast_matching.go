package prediction

import (
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/PuerkitoBio/goquery"
)

type forecast struct {
	id, sport, league, start, outcome, odds string
	teams                                   [2]string
}

var (
	eventLink    = regexp.MustCompile(`^/event/([0-9]+)(?:-|$)`)
	startPattern = regexp.MustCompile(`^([0-9]{1,2}) +([а-яё]+)\.? +([0-9]{1,2}):([0-9]{2})$`)
)

func splitTeams(value string) [2]string {
	words := strings.Fields(value)
	separator := -1
	for i, word := range words {
		switch word {
		case "-", "—", "–", "−":
			if separator >= 0 {
				return [2]string{}
			}
			separator = i
		}
	}
	if separator <= 0 || separator == len(words)-1 {
		return [2]string{}
	}
	return [2]string{strings.Join(words[:separator], " "), strings.Join(words[separator+1:], " ")}
}

func parseForecasts(body io.Reader) ([]forecast, error) {
	doc, err := goquery.NewDocumentFromReader(body)
	if err != nil {
		return nil, fmt.Errorf("ошибка парсинга HTML: %w", err)
	}
	var cards []forecast
	doc.Find(".UserBet").Each(func(_ int, card *goquery.Selection) {
		sides := card.Find(".sides span").FilterFunction(func(_ int, side *goquery.Selection) bool {
			return cleanText(side.Text()) != ""
		})
		if sides.Length() != 2 {
			return
		}
		link, _ := card.Find(".sides a").First().Attr("href")
		id := eventLink.FindStringSubmatch(link)
		sport, _ := card.Find(".sportType").First().Attr("title")
		start := card.Find(".time-event").First()
		details := card.Find(".exspres")
		item := forecast{
			teams:   [2]string{cleanText(sides.Eq(0).Text()), cleanText(sides.Eq(1).Text())},
			sport:   sport,
			start:   cleanText(start.Find("span").First().Text()) + " " + cleanText(start.Find("div").First().Text()),
			league:  cleanText(details.Find("a[href*='/champ/']").First().Text()),
			outcome: cleanText(details.Find(".col-6.d-block.d-md-none.order-1").First().Text()),
			odds:    cleanText(details.Find(".col-6.d-block.d-md-none.order-2").First().Text()),
		}
		if len(id) == 2 {
			item.id = id[1]
		}
		cards = append(cards, item)
	})
	if len(cards) == 0 {
		return nil, fmt.Errorf("в HTML нет карточек прогнозов с двумя командами")
	}
	return cards, nil
}

func cleanText(value string) string { return strings.Join(strings.Fields(value), " ") }

func nameTokens(name string) []string {
	return strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.IsMark(r)
	})
}

// Scores order the evidence. They are not probabilities.
func nameScore(expected, actual string) int {
	left, right := nameTokens(expected), nameTokens(actual)
	if len(left) == 0 || len(right) == 0 {
		return 0
	}
	if strings.Join(left, " ") == strings.Join(right, " ") {
		return 100
	}
	if strings.Join(withoutClubPrefix(left), " ") == strings.Join(withoutClubPrefix(right), " ") {
		return 95
	}
	if len(left) != len(right) {
		return 0
	}
	used := make([]bool, len(right))
	missing := make([]string, 0, len(left))
	for _, token := range left {
		found := false
		for i, other := range right {
			if !used[i] && token == other {
				used[i], found = true, true
				break
			}
		}
		if !found {
			missing = append(missing, token)
		}
	}
	if len(missing) == 0 {
		return 95
	}
	// Require an exact anchor and corroboration for each remaining token.
	if len(missing) == len(left) || len(missing) > 2 {
		return 0
	}
	for _, token := range missing {
		match := -1
		for i, other := range right {
			if used[i] || !nearToken(token, other) {
				continue
			}
			if match >= 0 {
				return 0
			}
			match = i
		}
		if match < 0 {
			return 0
		}
		used[match] = true
	}
	return 75
}

func withoutClubPrefix(tokens []string) []string {
	if len(tokens) > 1 && (tokens[0] == "фк" || tokens[0] == "fc") {
		return tokens[1:]
	}
	return tokens
}

// Partial names are accepted only with an exact opponent and confirmed metadata.
func sharedTeamWord(a, b string) bool {
	left, right := nameTokens(a), nameTokens(b)
	if squadMarker.MatchString(strings.Join(left, " ")) || squadMarker.MatchString(strings.Join(right, " ")) {
		return false
	}
	for _, word := range left {
		if len([]rune(word)) < 4 || strings.ContainsFunc(word, unicode.IsNumber) {
			continue
		}
		switch word {
		case "club", "team", "клуб", "спорт", "city", "united", "спортинг", "спортивный":
			continue
		}
		for _, other := range right {
			if word == other {
				return true
			}
		}
	}
	return false
}

var squadMarker = regexp.MustCompile(`(^| )(?:[0-9]+|(?:u|ю)[0-9]+|b|б|ii|iii|women|woman|ladies|female|w|ж|жен[а-я]*|дубл[а-я]*|рез|резерв[а-я]*|res|reserves?|youth|academy|мол[а-я]*|юнош[а-я]*)( |$)`)

func nearToken(a, b string) bool {
	if strings.ContainsFunc(a, unicode.IsNumber) || strings.ContainsFunc(b, unicode.IsNumber) {
		return false
	}
	x, y := []rune(a), []rune(b)
	if len(x) > len(y) {
		return nearToken(b, a)
	}
	if len(x) >= 3 && len(x) <= 4 && len(y) >= len(x)+2 && strings.HasPrefix(b, a) {
		return true
	}
	if len(x) < 5 || len(y)-len(x) > 1 {
		return false
	}
	// Distance at most one, allowing a substitution, insertion or deletion.
	for i := range x {
		if x[i] == y[i] {
			continue
		}
		if len(x) == len(y) {
			return string(x[i+1:]) == string(y[i+1:])
		}
		return string(x[i:]) == string(y[i+1:])
	}
	return true
}

func startKey(value string) string {
	parts := startPattern.FindStringSubmatch(strings.ToLower(cleanText(value)))
	if parts == nil {
		return ""
	}
	months := []string{"янв", "фев", "мар", "апр", "мая", "июн", "июл", "авг", "сен", "окт", "ноя", "дек"}
	for i, month := range months {
		if strings.HasPrefix(parts[2], month) || i == 4 && parts[2] == "май" {
			day, _ := strconv.Atoi(parts[1])
			hour, _ := strconv.Atoi(parts[3])
			minute, _ := strconv.Atoi(parts[4])
			if day >= 1 && day <= 31 && hour < 24 && minute < 60 {
				return fmt.Sprintf("%02d-%02d %02d:%02d", i+1, day, hour, minute)
			}
		}
	}
	return ""
}

func selectForecast(query forecast, cards []forecast, logger *slog.Logger) (string, error) {
	if query.teams == [2]string{} {
		return "", fmt.Errorf("не удалось разделить команды")
	}
	best, runnerUp := 0, 0
	var bestConfirmed bool
	var selected forecast
	var swapped bool
	start := startKey(query.start)
	logger.Debug("поиск прогноза", "teams", query.teams, "normalized", [2][]string{nameTokens(query.teams[0]), nameTokens(query.teams[1])}, "cards", len(cards))
	for _, card := range cards {
		sport := compareField(query.sport, card.sport)
		league := compareField(query.league, card.league)
		date := compareField(start, startKey(card.start))
		for first := range card.teams {
			a, b := nameScore(query.teams[0], card.teams[first]), nameScore(query.teams[1], card.teams[1-first])
			score := min(a, b)
			confirmed := sport == 1 && league == 1 && date == 1
			partial := score == 0 && confirmed && (a == 100 && sharedTeamWord(query.teams[1], card.teams[1-first]) ||
				b == 100 && sharedTeamWord(query.teams[0], card.teams[first]))
			if partial {
				score = 50
			}
			reason := "candidate"
			switch {
			case score == 0:
				reason = "team_mismatch"
			case sport < 0 || league < 0 || date < 0:
				reason = "metadata_conflict"
			case score < 95 && (!confirmed || max(a, b) < 95):
				reason = "insufficient_evidence"
			}
			logger.Debug("проверка карточки", "id", card.id, "teams", card.teams, "home_score", a, "away_score", b, "confidence", score,
				"sport_match", sport, "league_match", league, "start_match", date, "swapped", first == 1, "shared_word_fallback", partial, "reason", reason)
			if reason != "candidate" {
				continue
			}
			// Compare name scores only among candidates in the strongest
			// metadata tier. An unknown start cannot outweigh a confirmed event.
			if bestConfirmed && !confirmed {
				continue
			}
			if confirmed && !bestConfirmed {
				best, runnerUp = 0, 0
				bestConfirmed = true
			}
			if score > best {
				runnerUp, best, selected, swapped = best, score, card, first == 1
			} else {
				runnerUp = max(runnerUp, score)
			}
		}
	}
	if best == 0 {
		return "", fmt.Errorf("ставка для матча %q не найдена", query.teams)
	}
	if runnerUp > 0 && best-runnerUp <= 5 {
		logger.Debug("неоднозначный прогноз", "best", best, "runner_up", runnerUp, "id", selected.id)
		return "", fmt.Errorf("неоднозначная ставка для матча %q", query.teams)
	}
	if selected.outcome == "" {
		return "", fmt.Errorf("исход не найден для события %s", selected.id)
	}
	logger.Debug("прогноз выбран", "id", selected.id, "confidence", best, "swapped", swapped)
	if swapped {
		switch selected.outcome {
		case "Победа в матче К1":
			return "Победа в матче К2", nil
		case "Победа в матче К2":
			return "Победа в матче К1", nil
		default:
			return "", fmt.Errorf("нельзя перенести исход при перестановке команд события %s", selected.id)
		}
	}
	return selected.outcome, nil
}

func compareField(a, b string) int {
	a, b = strings.Join(nameTokens(a), " "), strings.Join(nameTokens(b), " ")
	if a == "" || b == "" {
		return 0
	}
	if a == b {
		return 1
	}
	return -1
}
