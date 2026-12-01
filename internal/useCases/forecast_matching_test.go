package prediction

import (
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
)

func TestKamilfoForecast(t *testing.T) {
	body, err := os.Open("testdata/kamilfo.html")
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	cards, err := parseForecasts(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(cards) != 1 || cards[0].id != "7128078" || cards[0].odds != "~3.5" {
		t.Fatalf("unexpected cards: %+v", cards)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	p := NewPredictionService(logger)
	_, sport, league, teams, start, _, err := p.ExtractCapperAndMatch(`Каппер - Kamilfo добавил,
Новый прогноз - -
Баскетбол
Чемпионат Португалии. 2-й дивизион
Пад.Рибеиро Салезиануш - УАА Аросо,
Начало матча 01 декабря 19:30
КФ ~3.5, Ставка 400у.е.`)
	if err != nil {
		t.Fatal(err)
	}
	query := forecast{teams: splitTeams(teams), sport: sport, league: league, start: start}
	for _, tt := range []struct {
		name      string
		change    func(*forecast)
		duplicate bool
		want      string
		wantError string
	}{
		{name: "abbreviation and transliteration variant", want: "Победа в матче К2"},
		{name: "wrong time", change: func(c *forecast) { c.start = "02 дек. 19:30" }, wantError: "не найдена"},
		{name: "wrong league", change: func(c *forecast) { c.league = "Другая лига" }, wantError: "не найдена"},
		{name: "one side only", change: func(c *forecast) { c.teams[0] = "Незнакомая команда" }, wantError: "не найдена"},
		{name: "short partial name", change: func(c *forecast) { c.teams[1] = "УАА" }, wantError: "не найдена"},
		{name: "ambiguous", duplicate: true, wantError: "неоднозначная"},
		{name: "swapped", change: func(c *forecast) { c.teams[0], c.teams[1] = c.teams[1], c.teams[0] }, want: "Победа в матче К1"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			card := cards[0]
			if tt.change != nil {
				tt.change(&card)
			}
			candidates := []forecast{card}
			if tt.duplicate {
				candidates = append(candidates, card)
			}
			got, err := selectForecast(query, candidates, logger)
			if tt.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantError) {
					t.Fatalf("got %q, %v; want error containing %q", got, err, tt.wantError)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("got %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

func TestTeamNames(t *testing.T) {
	for _, tt := range []struct {
		left, right string
		want        int
	}{
		{"Аросо УАА", "УАА Аросо", 95},
		{"УАА", "УАВ", 0},
		{"Порту U21", "Порту U23", 0},
		{"Порту II", "Порту", 0},
		{"ФК Порту", "Порту", 95},
		{"Porto", "FC Porto", 95},
		{"ФК Порту II", "Порту", 0},
		{"Рио-де-Жанейро", "РИО де Жанейро", 100},
		{"Серра Макаенсе", "Серра Макаенссе", 75},
	} {
		if got := nameScore(tt.left, tt.right); got != tt.want {
			t.Errorf("%q vs %q: got %d, want %d", tt.left, tt.right, got, tt.want)
		}
	}
	for _, dash := range []string{"-", "—", "–", "−"} {
		if got := splitTeams("Рио-де-Жанейро " + dash + " Серра"); got != [2]string{"Рио-де-Жанейро", "Серра"} {
			t.Errorf("separator %q: got %v", dash, got)
		}
	}
}

func TestSelectForecastPrefersConfirmedEvent(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	query := forecast{teams: [2]string{"Серра Макаенсе", "УАА Аросо"}, sport: "Баскетбол", league: "Дивизион", start: "01 декабря 19:30"}
	unknown := query
	unknown.start = ""
	unknown.outcome = "Победа в матче К1"
	confirmed := query
	confirmed.teams[0] = "Серра Макаенссе"
	confirmed.outcome = "Победа в матче К2"

	for _, cards := range [][]forecast{{unknown, confirmed}, {confirmed, unknown}} {
		got, err := selectForecast(query, cards, logger)
		if err != nil || got != confirmed.outcome {
			t.Fatalf("got %q, %v; want %q", got, err, confirmed.outcome)
		}
	}
}

func TestParseForecastsIgnoresEmptyTeamSpans(t *testing.T) {
	html := `<div class="UserBet"><div class="sides">
		<span>Порту</span><span> &nbsp; </span><span>Бенфика</span>
	</div></div>`
	cards, err := parseForecasts(strings.NewReader(html))
	if err != nil || len(cards) != 1 || cards[0].teams != [2]string{"Порту", "Бенфика"} {
		t.Fatalf("unexpected cards: %+v, %v", cards, err)
	}
}
