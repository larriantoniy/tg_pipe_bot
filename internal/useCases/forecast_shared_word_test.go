package prediction

import (
	"io"
	"log/slog"
	"strings"
	"testing"
)

func TestSharedTeamWordFallback(t *testing.T) {
	query := forecast{teams: [2]string{"Палангос Олимпас", "Кретинга"}, sport: "Баскетбол", league: "Чемпионат Литвы. НКЛ", start: "03 декабря 20:00"}
	card := query
	card.teams[0], card.start, card.outcome = "Палангос Паланга", "03 дек. 20:00", "Победа в матче К1"
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, tt := range []struct {
		name      string
		change    func(*forecast)
		duplicate bool
		want      string
		wantError string
	}{
		{name: "verified", want: card.outcome},
		{name: "unknown time", change: func(c *forecast) { c.start = "" }, wantError: "не найдена"},
		{name: "different time", change: func(c *forecast) { c.start = "03 дек. 20:30" }, wantError: "не найдена"},
		{name: "different league", change: func(c *forecast) { c.league = "Другая лига" }, wantError: "не найдена"},
		{name: "reserve", change: func(c *forecast) { c.teams[0] += " II" }, wantError: "не найдена"},
		{name: "abbreviated reserve", change: func(c *forecast) { c.teams[0] += " (рез.)" }, wantError: "не найдена"},
		{name: "both partial", change: func(c *forecast) { c.teams[1] += " Арена" }, wantError: "не найдена"},
		{name: "reversed", change: func(c *forecast) { c.teams[0], c.teams[1] = c.teams[1], c.teams[0] }, want: "Победа в матче К2"},
		{name: "ambiguous", duplicate: true, wantError: "неоднозначная"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			updated := card
			if tt.change != nil {
				tt.change(&updated)
			}
			cards := []forecast{updated}
			if tt.duplicate {
				cards = append(cards, card)
			}
			got, err := selectForecast(query, cards, logger)
			if tt.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantError) {
					t.Fatalf("got %q, %v; want error containing %q", got, err, tt.wantError)
				}
			} else if err != nil || got != tt.want {
				t.Fatalf("got %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}
