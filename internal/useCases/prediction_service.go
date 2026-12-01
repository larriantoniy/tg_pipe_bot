package prediction

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/larriantoniy/tg_pipe_bot/internal/domain"
)

type PredictionService struct {
	outcomeRe    *regexp.Regexp
	logger       *slog.Logger
	coefRe       *regexp.Regexp
	capperLineRe *regexp.Regexp
	startLineRe  *regexp.Regexp
}

func NewPredictionService(logger *slog.Logger) *PredictionService {
	return &PredictionService{
		logger:       logger,
		coefRe:       regexp.MustCompile(`~?\s*\d+(?:[.,]\d+)?`),
		capperLineRe: regexp.MustCompile(`^Каппер\s*-\s*([^\s,]+)(?:\s+добавил)?[,;]?\s*$`),
		startLineRe:  regexp.MustCompile(`(?i)^Начало\s+матча\s+(.+)$`),
	}
}
func (p *PredictionService) FormatBetMessage(
	sport, league, date, teams, outcome, coef string,
) string {

	var b strings.Builder

	// Заголовок
	if sport != "" {
		fmt.Fprintln(&b, sport)
	}
	if league != "" {
		fmt.Fprintln(&b, league)
	}
	if sport != "" || league != "" {
		fmt.Fprintln(&b)
	}

	// Основной блок
	fmt.Fprintf(&b, "🕓 %s\n", strings.TrimSpace(date))
	fmt.Fprintf(&b, "%s\n\n", strings.TrimSpace(teams))

	// Исход
	if strings.TrimSpace(outcome) == "" {
		outcome = "—"
	}
	fmt.Fprintf(&b, "🎯 %s\n", strings.TrimSpace(outcome))

	// Коэффициент
	coef = strings.TrimSpace(coef)
	if coef == "" {
		coef = "?"
	}

	fmt.Fprintf(&b, "📈 Кф: %s", coef)

	return b.String()
}

func (p *PredictionService) GetOutcomeOnly(capper, teams, baseURL string) (string, error) {
	return p.getOutcome(capper, teams, baseURL, "", "", "")
}

func (p *PredictionService) getOutcome(capper, teams, baseURL, sport, league, start string) (string, error) {
	url := fmt.Sprintf("%s%s/bets?_pjax=%%23profile", strings.TrimRight(baseURL, "/")+"/", capper)

	client := http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return "", fmt.Errorf("не удалось загрузить страницу: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("статус %d при загрузке %s", resp.StatusCode, url)
	}

	cards, err := parseForecasts(resp.Body)
	if err != nil {
		return "", err
	}
	query := forecast{teams: splitTeams(teams), sport: sport, league: league, start: start}
	return selectForecast(query, cards, p.logger)
}

// ExtractCapperAndMatch парсит ТОЛЬКО сообщения строго заданного формата.
// / вида
//
// Каппер - NeNaZavode добавил,
// Новый прогноз - -
// Футбол
// Чемпионат Бразилии. Лига Кариока B2
// Рио-де-Жанейро - Серра Макаенсе,
// Начало матча 02 ноября 21:00
// КФ ~2, Ставка 400у.е.

// Возвращает ошибку, если формат не совпадает или найден исход (ставка).
func (p *PredictionService) ExtractCapperAndMatch(message string) (
	capper string,
	sport string,
	league string,
	teams string,
	date string,
	coef string,
	err error,
) {
	// normalize
	msg := strings.ReplaceAll(message, "\r\n", "\n")
	msg = strings.ReplaceAll(msg, "\r", "\n")

	lines := []string{}
	for _, l := range strings.Split(msg, "\n") {
		trim := strings.TrimSpace(l)
		if trim != "" {
			lines = append(lines, trim)
		}
	}

	// We expect at least 7 meaningful lines
	if len(lines) < 7 {
		return "", "", "", "", "", "", errors.New("неполное сообщение")
	}

	// 1) Каппер
	if m := p.capperLineRe.FindStringSubmatch(lines[0]); len(m) == 2 {
		capper = m[1]
	} else {
		return "", "", "", "", "", "", errors.New("неверная строка каппера")
	}

	// 2) Проверка маркера
	if lines[1] != "Новый прогноз - -" {
		return "", "", "", "", "", "", errors.New("ожидался маркер 'Новый прогноз - -'")
	}

	// 3) спорт
	sport = lines[2]

	// 4) лига
	league = lines[3]

	// 5) команды
	if !strings.HasSuffix(lines[4], ",") || splitTeams(strings.TrimSuffix(lines[4], ",")) == [2]string{} {
		return "", "", "", "", "", "", fmt.Errorf("некорректная строка команд: %s", lines[4])
	}
	teams = strings.TrimRight(lines[4], ", ")

	// 6) дата
	if m := p.startLineRe.FindStringSubmatch(lines[5]); len(m) == 2 {
		date = strings.TrimSpace(m[1]) // "05 ноября 15:15"
	} else {
		return "", "", "", "", "", "", errors.New("неверная строка даты")
	}

	// 7) коэффициент на последней строке
	coef = p.coefRe.FindString(lines[6])
	if coef == "" {
		return "", "", "", "", "", "", errors.New("не найден коэффициент")
	}

	return capper, sport, league, teams, date, coef, nil
}

func (p *PredictionService) GetFormatedPrediction(msg domain.Message, baseURL string) (string, string, error) {
	// 1) Достаём capper / teams / sport / league/ date из текста входящего сообщения
	if msg.Text == "" {
		return "", "", errors.New("пустое сообщение")
	}
	capper, sport, league, teams, date, coef, err := p.ExtractCapperAndMatch(msg.Text)
	if err != nil {
		p.logger.Error("extract capper/match failed", "err", err)
		return "", "", err
	}
	p.logger.Warn("GetFormatedPrediction AFTER ExtractCapperAndMatch", "capper", capper, " sport", sport, "league", league, "teams", teams, "date", date, "coef", coef)

	// 2) Парсим сайт каппера и находим исход и кф
	outcome, err := p.getOutcome(capper, teams, baseURL, sport, league, date)
	if err != nil {
		p.logger.Error("fetch forecast failed", "capper", capper, "teams", teams, "date", date, "err", err)
		return "", "", err
	}
	p.logger.Warn("GetFormatedPrediction AFTER GETOUTCOME ONLY", "outcome", outcome)

	// 4) Формируем финальный текст сообщения
	formatted := p.FormatBetMessage(
		sport,
		league,
		date,
		teams,
		outcome,
		coef,
	)

	return capper, formatted, nil
}
