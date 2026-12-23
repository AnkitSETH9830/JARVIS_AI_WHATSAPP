package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/rand"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"whatsapp-bot/pkg/gemini"
)

// -----------------------------------------------------------------------------
// Keyless fallbacks.
//
// PrismX runs with or without an AI key. When GEMINI_API_KEY /
// OPENROUTER_API_KEY / GROQ_API_KEY are absent, the utility commands fall back
// to free, keyless endpoints instead of failing silently.
// -----------------------------------------------------------------------------

func aiConfigured() bool {
	return gemini.GlobalClient != nil && gemini.GlobalClient.HasKey()
}

const aiMissingNote = "⚠️ *AI provider not configured.*\nAdd `GEMINI_API_KEY`, `OPENROUTER_API_KEY` or `GROQ_API_KEY` to `.env` and restart."

func aiMissing(c *CommandContext) (bool, error) {
	return true, c.ReplyText(aiMissingNote)
}

var fallbackHTTP = &http.Client{Timeout: 15 * time.Second}

// ---------------------------------------------------------------- calculator

// localCalc evaluates arithmetic without any network call.
// Supports + - * / % ^, parentheses, unary minus, and "N% of X".
func localCalc(input string) (string, error) {
	expr := strings.TrimSpace(input)
	if expr == "" {
		return "", fmt.Errorf("empty expression")
	}
	expr = strings.ReplaceAll(expr, ",", "")
	expr = strings.ReplaceAll(expr, "×", "*")
	expr = strings.ReplaceAll(expr, "÷", "/")
	expr = strings.ReplaceAll(expr, "^", "^")
	// "15% of 4500" -> "(15/100)*4500"
	expr = rewritePercentOf(expr)

	p := &calcParser{s: expr}
	val, err := p.parseExpr()
	if err != nil {
		return "", err
	}
	p.skip()
	if p.i < len(p.s) {
		return "", fmt.Errorf("unexpected %q", p.s[p.i:])
	}
	if math.IsNaN(val) || math.IsInf(val, 0) {
		return "", fmt.Errorf("not a finite number")
	}
	return formatNumber(val), nil
}

func rewritePercentOf(s string) string {
	// scan for "<number>% of"
	out := strings.Builder{}
	i := 0
	for i < len(s) {
		if s[i] == '%' {
			// walk back to grab the number
			j := i - 1
			for j >= 0 && (s[j] == '.' || (s[j] >= '0' && s[j] <= '9')) {
				j--
			}
			num := strings.TrimSpace(s[j+1 : i])
			rest := s[i+1:]
			if num != "" && strings.HasPrefix(strings.TrimLeft(rest, " "), "of") {
				after := strings.TrimLeft(rest, " ")
				after = after[len("of"):]
				out.Reset()
				out.WriteString(s[:j+1])
				out.WriteString("(" + num + "/100)*")
				s = after
				i = 0
				continue
			}
		}
		out.WriteByte(s[i])
		i++
	}
	return out.String() + s[i:]
}

type calcParser struct {
	s string
	i int
}

func (p *calcParser) skip() {
	for p.i < len(p.s) && (p.s[p.i] == ' ' || p.s[p.i] == '\t') {
		p.i++
	}
}

func (p *calcParser) parseExpr() (float64, error) {
	left, err := p.parseTerm()
	if err != nil {
		return 0, err
	}
	for {
		p.skip()
		if p.i >= len(p.s) {
			return left, nil
		}
		op := p.s[p.i]
		if op != '+' && op != '-' {
			return left, nil
		}
		p.i++
		right, err := p.parseTerm()
		if err != nil {
			return 0, err
		}
		if op == '+' {
			left += right
		} else {
			left -= right
		}
	}
}

func (p *calcParser) parseTerm() (float64, error) {
	left, err := p.parseFactor()
	if err != nil {
		return 0, err
	}
	for {
		p.skip()
		if p.i >= len(p.s) {
			return left, nil
		}
		op := p.s[p.i]
		if op != '*' && op != '/' && op != '%' {
			return left, nil
		}
		p.i++
		right, err := p.parseFactor()
		if err != nil {
			return 0, err
		}
		switch op {
		case '*':
			left *= right
		case '/':
			if right == 0 {
				return 0, fmt.Errorf("division by zero")
			}
			left /= right
		case '%':
			if right == 0 {
				return 0, fmt.Errorf("modulo by zero")
			}
			left = math.Mod(left, right)
		}
	}
}

func (p *calcParser) parseFactor() (float64, error) {
	p.skip()
	if p.i >= len(p.s) {
		return 0, fmt.Errorf("unexpected end")
	}
	if p.s[p.i] == '-' {
		p.i++
		v, err := p.parseFactor()
		return -v, err
	}
	if p.s[p.i] == '+' {
		p.i++
		return p.parseFactor()
	}
	base, err := p.parseAtom()
	if err != nil {
		return 0, err
	}
	p.skip()
	if p.i < len(p.s) && p.s[p.i] == '^' {
		p.i++
		exp, err := p.parseFactor()
		if err != nil {
			return 0, err
		}
		return math.Pow(base, exp), nil
	}
	return base, nil
}

func (p *calcParser) parseAtom() (float64, error) {
	p.skip()
	if p.i >= len(p.s) {
		return 0, fmt.Errorf("unexpected end")
	}
	if p.s[p.i] == '(' {
		p.i++
		v, err := p.parseExpr()
		if err != nil {
			return 0, err
		}
		p.skip()
		if p.i >= len(p.s) || p.s[p.i] != ')' {
			return 0, fmt.Errorf("missing )")
		}
		p.i++
		return v, nil
	}
	start := p.i
	for p.i < len(p.s) && (p.s[p.i] == '.' || (p.s[p.i] >= '0' && p.s[p.i] <= '9')) {
		p.i++
	}
	if start == p.i {
		return 0, fmt.Errorf("unexpected %q", p.s[p.i])
	}
	return strconv.ParseFloat(p.s[start:p.i], 64)
}

func formatNumber(v float64) string {
	if v == math.Trunc(v) && math.Abs(v) < 1e15 {
		return strconv.FormatInt(int64(v), 10)
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// ---------------------------------------------------------------- dictionary

type dictEntry struct {
	Word     string `json:"word"`
	Phonetic string `json:"phonetic"`
	Meanings []struct {
		PartOfSpeech string `json:"partOfSpeech"`
		Definitions  []struct {
			Definition string `json:"definition"`
			Example    string `json:"example"`
		} `json:"definitions"`
	} `json:"meanings"`
}

func freeDefine(ctx context.Context, word string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		"https://api.dictionaryapi.dev/api/v2/entries/en/"+url.PathEscape(word), nil)
	if err != nil {
		return "", err
	}
	resp, err := fallbackHTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("no definition found for %q", word)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	var entries []dictEntry
	if err := json.Unmarshal(raw, &entries); err != nil || len(entries) == 0 {
		return "", fmt.Errorf("no definition found for %q", word)
	}

	var sb strings.Builder
	e := entries[0]
	sb.WriteString(fmt.Sprintf("📖 *%s*", e.Word))
	if e.Phonetic != "" {
		sb.WriteString(" " + e.Phonetic)
	}
	sb.WriteString("\n\n")
	count := 0
	for _, m := range e.Meanings {
		if len(m.Definitions) == 0 {
			continue
		}
		sb.WriteString(fmt.Sprintf("_%s_\n", m.PartOfSpeech))
		for _, d := range m.Definitions {
			if count >= 3 {
				break
			}
			count++
			sb.WriteString(fmt.Sprintf("%d. %s\n", count, d.Definition))
			if d.Example != "" {
				sb.WriteString(fmt.Sprintf("   _\"%s\"_\n", d.Example))
			}
		}
		if count >= 3 {
			break
		}
	}
	if count == 0 {
		return "", fmt.Errorf("no definition found for %q", word)
	}
	return strings.TrimRight(sb.String(), "\n"), nil
}

// ---------------------------------------------------------------- weather

type wttrResponse struct {
	Current []struct {
		TempC       string `json:"temp_C"`
		FeelsLikeC  string `json:"FeelsLikeC"`
		Humidity    string `json:"humidity"`
		WindKmph    string `json:"windspeedKmph"`
		WindDir     string `json:"winddir16Point"`
		Observation string `json:"observation_time"`
		WeatherDesc []struct {
			Value string `json:"value"`
		} `json:"weatherDesc"`
	} `json:"current_condition"`
	Weather []struct {
		Date     string `json:"date"`
		MaxtempC string `json:"maxtempC"`
		MintempC string `json:"mintempC"`
	} `json:"weather"`
	Nearest []struct {
		Area []struct {
			Name string `json:"name"`
		} `json:"areaName"`
	} `json:"nearest_area"`
}

func freeWeather(ctx context.Context, city string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		"https://wttr.in/"+url.PathEscape(strings.ReplaceAll(city, " ", "+"))+"?format=j1", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "curl/8.0")
	resp, err := fallbackHTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("weather service returned %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return "", err
	}
	var w wttrResponse
	if err := json.Unmarshal(raw, &w); err != nil || len(w.Current) == 0 {
		return "", fmt.Errorf("weather service returned nothing")
	}
	c := w.Current[0]
	desc := ""
	if len(c.WeatherDesc) > 0 {
		desc = c.WeatherDesc[0].Value
	}
	place := city
	if len(w.Nearest) > 0 && len(w.Nearest[0].Area) > 0 && w.Nearest[0].Area[0].Name != "" {
		place = w.Nearest[0].Area[0].Name
	}
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("🌤️ *Weather — %s*\n\n", place))
	sb.WriteString(fmt.Sprintf("🌡 Temp: *%s°C* (feels %s°C)\n", c.TempC, c.FeelsLikeC))
	if desc != "" {
		sb.WriteString(fmt.Sprintf("☁️ %s\n", desc))
	}
	sb.WriteString(fmt.Sprintf("💧 Humidity: %s%%\n", c.Humidity))
	sb.WriteString(fmt.Sprintf("💨 Wind: %s km/h %s\n", c.WindKmph, c.WindDir))
	if len(w.Weather) > 0 {
		t := w.Weather[0]
		sb.WriteString(fmt.Sprintf("📈 Today: %s°C / %s°C\n", t.MaxtempC, t.MintempC))
	}
	sb.WriteString(fmt.Sprintf("🕒 Observed: %s\n", c.Observation))
	sb.WriteString("_via wttr.in_")
	return sb.String(), nil
}

// ---------------------------------------------------------------- translate

var langCodes = map[string]string{
	"english": "en", "hindi": "hi", "bengali": "bn", "spanish": "es",
	"french": "fr", "german": "de", "japanese": "ja", "chinese": "zh-CN",
	"arabic": "ar", "russian": "ru", "tamil": "ta", "telugu": "te",
	"marathi": "mr", "gujarati": "gu", "punjabi": "pa", "urdu": "ur",
	"korean": "ko", "portuguese": "pt", "italian": "it", "turkish": "tr",
	"dutch": "nl", "nepali": "ne", "malayalam": "ml", "kannada": "kn",
	"odia": "or", "assamese": "as", "sinhala": "si", "thai": "th",
	"vietnamese": "vi", "indonesian": "id", "malay": "ms", "polish": "pl",
}

func langCode(name string) string {
	n := strings.ToLower(strings.TrimSpace(name))
	if c, ok := langCodes[n]; ok {
		return c
	}
	if len(n) == 2 {
		return n
	}
	return "en"
}

// guessSource picks a source language for the free endpoint.
func guessSource(text string) string {
	for _, r := range text {
		switch {
		case r >= 0x0900 && r <= 0x097F:
			return "hi"
		case r >= 0x0980 && r <= 0x09FF:
			return "bn"
		case r >= 0x0A00 && r <= 0x0A7F:
			return "pa"
		case r >= 0x0B80 && r <= 0x0BFF:
			return "ta"
		case r >= 0x0C00 && r <= 0x0C7F:
			return "te"
		case r >= 0x0A80 && r <= 0x0AFF:
			return "gu"
		case r >= 0x0600 && r <= 0x06FF:
			return "ar"
		case r >= 0x4E00 && r <= 0x9FFF:
			return "zh-CN"
		case r >= 0x3040 && r <= 0x30FF:
			return "ja"
		case r >= 0xAC00 && r <= 0xD7AF:
			return "ko"
		case r >= 0x0400 && r <= 0x04FF:
			return "ru"
		}
	}
	return "en"
}

func freeTranslate(ctx context.Context, text, targetLang string) (string, error) {
	src := guessSource(text)
	dst := langCode(targetLang)
	if src == dst {
		src = "en"
		if dst == "en" {
			src = "hi"
		}
	}
	endpoint := fmt.Sprintf("https://api.mymemory.translated.net/get?q=%s&langpair=%s|%s",
		url.QueryEscape(text), url.QueryEscape(src), url.QueryEscape(dst))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	resp, err := fallbackHTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("translation service returned %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	var out struct {
		ResponseData struct {
			TranslatedText string `json:"translatedText"`
		} `json:"responseData"`
		ResponseStatus interface{} `json:"responseStatus"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", err
	}
	if strings.TrimSpace(out.ResponseData.TranslatedText) == "" {
		return "", fmt.Errorf("no translation returned")
	}
	return out.ResponseData.TranslatedText, nil
}

// ---------------------------------------------------------------- image search

// freeImageSearch finds a picture through Wikipedia when no Serper key is set.
func freeImageSearch(ctx context.Context, query string) (imageURL, title string, err error) {
	endpoint := "https://en.wikipedia.org/w/api.php?action=query&generator=search" +
		"&gsrsearch=" + url.QueryEscape(query) +
		"&gsrlimit=1&prop=pageimages&piprop=thumbnail&pithumbsize=1024&format=json"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", "PrismX/1.0 (https://ankitseth.in)")
	resp, err := fallbackHTTP.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", "", fmt.Errorf("image search returned %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", "", err
	}
	var out struct {
		Query struct {
			Pages map[string]struct {
				Title     string `json:"title"`
				Thumbnail struct {
					Source string `json:"source"`
				} `json:"thumbnail"`
			} `json:"pages"`
		} `json:"query"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", "", err
	}
	for _, p := range out.Query.Pages {
		if p.Thumbnail.Source != "" {
			return p.Thumbnail.Source, p.Title, nil
		}
	}
	return "", "", fmt.Errorf("no images found for %q", query)
}

// ---------------------------------------------------------------- fact / quote

var localFacts = []string{
	"Honey never spoils — pots found in Egyptian tombs were still edible after 3,000 years.",
	"Octopuses have three hearts and blue blood; two hearts stop when they swim.",
	"A day on Venus is longer than its year: 243 Earth days to spin once, 225 to orbit.",
	"Bananas are slightly radioactive because they contain potassium-40.",
	"The first computer bug was an actual moth, logged by Grace Hopper's team in 1947.",
	"Sharks predate trees — they have existed for about 450 million years.",
	"Lightning strikes the Earth roughly 8 million times every day.",
	"Your body contains about 0.2 mg of gold, mostly in your blood.",
	"A teaspoon of neutron star material would weigh about 6 billion tonnes.",
	"Water can boil and freeze at the same time at the triple point, 0.01 °C and 611 Pa.",
}

var localQuotes = []string{
	"\"Simplicity is the ultimate sophistication.\" — Leonardo da Vinci",
	"\"The best way out is always through.\" — Robert Frost",
	"\"What we think, we become.\" — Buddha",
	"\"Make it work, make it right, make it fast.\" — Kent Beck",
	"\"Luck is what happens when preparation meets opportunity.\" — Seneca",
	"\"The only way to do great work is to love what you do.\" — Steve Jobs",
	"\"Not everything that counts can be counted.\" — William Bruce Cameron",
	"\"A ship in harbour is safe, but that is not what ships are for.\" — John A. Shedd",
	"\"Programs must be written for people to read.\" — Harold Abelson",
	"\"Well begun is half done.\" — Aristotle",
}

func localFactOrQuote(isFact bool) string {
	list := localQuotes
	if isFact {
		list = localFacts
	}
	return list[rand.Intn(len(list))]
}
