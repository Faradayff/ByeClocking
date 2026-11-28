package clients

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

type MyTeam2GoClocker struct {
	baseURL   string
	username  string
	password  string
	latitude  float64
	longitude float64
	client    *http.Client
}

// NewMyTeam2GoClocker creates a new MyTeam2Go clocker instance.
func NewMyTeam2GoClocker(company, username, password string, latitude, longitude float64) *MyTeam2GoClocker {
	jar, _ := cookiejar.New(nil)
	return &MyTeam2GoClocker{
		baseURL:   "https://" + company + ".myteam2go.com",
		username:  username,
		password:  password,
		latitude:  latitude,
		longitude: longitude,
		client: &http.Client{
			Jar: jar,
		},
	}
}

// NewMyTeam2GoTestClocker creates a MyTeam2GoClocker that targets an arbitrary
// host (scheme + host, e.g. "127.0.0.1:PORT") using the provided http.Client.
// Intended only for tests; the baseURL is set to "http://<host>" so that a
// local httptest.Server can be used instead of the real MyTeam2Go website.
func NewMyTeam2GoTestClocker(host, username, password string, latitude, longitude float64, client *http.Client) *MyTeam2GoClocker {
	return &MyTeam2GoClocker{
		baseURL:   "http://" + host,
		username:  username,
		password:  password,
		latitude:  latitude,
		longitude: longitude,
		client:    client,
	}
}

// workAssistanceAction describes a clock action to submit via the workAssistanceForm.
type workAssistanceAction struct {
	// optionLabel is the visible text of the option to select (e.g. "Inicio jornada laboral").
	optionLabel string
	// optionField is the JSF component name that holds the selected value.
	// When not clocked in, the server renders "inputOption"; once clocked in, it renders "outputOption".
	optionField string
	// logVerb is used in log messages to describe the action.
	logVerb string
}

var (
	actionClockIn  = workAssistanceAction{"Inicio jornada laboral", "inputOption", "clock-in"}
	actionPause    = workAssistanceAction{"Inicio Pausa", "outputOption", "clock-pause"}
	actionResume   = workAssistanceAction{"Reanudar jornada laboral", "inputOption", "clock-resume"}
	actionClockOut = workAssistanceAction{"Fin de jornada laboral", "outputOption", "clock-out"}
)

// ClockIn sends a clock-in request to MyTeam2Go.
func (c *MyTeam2GoClocker) ClockIn(ctx context.Context) error {
	if err := c.Login(ctx); err != nil {
		slog.Error("❌ Error logging in. Impossible to clock in", "error", err)
		return err
	}

	isReadyTo, err := c.isReadyTo(ctx, actionClockIn)
	if err != nil {
		slog.Warn("⚠️ Could not verify clock-in status before attempting", "error", err)
	}
	if !isReadyTo {
		slog.Debug("⏭️ Already clocked in, skipping")
		return nil
	}

	if err := c.submitWorkAssistance(ctx, actionClockIn); err != nil {
		slog.Error("❌ Clock-in failed", "error", err)
		return err
	}

	time.Sleep(2 * time.Second)
	isReadyTo, err = c.isReadyTo(ctx, actionClockOut)
	if err != nil {
		return fmt.Errorf("clock-in submitted but verification failed: %w", err)
	}
	if !isReadyTo {
		return fmt.Errorf("clock-in submitted but isReadyToClockOut still reports false")
	}

	slog.Debug("✅ Clock-in confirmed successfully")
	return nil
}

// ClockOut sends a clock-out request to MyTeam2Go.
func (c *MyTeam2GoClocker) ClockOut(ctx context.Context) error {
	if err := c.Login(ctx); err != nil {
		slog.Error("❌ Error logging in. Impossible to clock out", "error", err)
		return err
	}

	isReadyTo, err := c.isReadyTo(ctx, actionClockOut)
	if err != nil {
		slog.Warn("⚠️ Could not verify clock-in status before attempting", "error", err)
	}
	if !isReadyTo {
		slog.Debug("⏭️ Already clocked out, skipping")
		return nil
	}

	if err := c.submitWorkAssistance(ctx, actionClockOut); err != nil {
		slog.Error("❌ Clock-out failed", "error", err)
		return err
	}

	time.Sleep(2 * time.Second)
	isReadyTo, err = c.isReadyTo(ctx, actionClockOut)
	if err != nil {
		return fmt.Errorf("clock-out submitted but verification failed: %w", err)
	}
	if isReadyTo {
		return fmt.Errorf("clock-out submitted but isReadyToClockOut still reports true")
	}

	slog.Debug("✅ Clock-out submitted successfully")
	return nil
}

// ClockPause sends a lunch-pause request to MyTeam2Go.
func (c *MyTeam2GoClocker) ClockPause(ctx context.Context) error {
	if err := c.Login(ctx); err != nil {
		slog.Error("❌ Error logging in. Impossible to clock pause", "error", err)
		return err
	}

	isReadyTo, err := c.isReadyTo(ctx, actionPause)
	if err != nil {
		slog.Warn("⚠️ Could not verify clock-in status before attempting", "error", err)
	}
	if !isReadyTo {
		slog.Debug("⏭️ Already in pause, skipping")
		return nil
	}

	if err := c.submitWorkAssistance(ctx, actionPause); err != nil {
		slog.Error("❌ Clock-pause failed", "error", err)
		return err
	}

	time.Sleep(2 * time.Second)
	isReadyTo, err = c.isReadyTo(ctx, actionResume)
	if err != nil {
		return fmt.Errorf("clock-pause submitted but verification failed: %w", err)
	}
	if !isReadyTo {
		return fmt.Errorf("clock-pause submitted but isReadyToResume still reports false")
	}

	slog.Debug("✅ Clock-pause submitted successfully")
	return nil
}

// ClockResume sends a resume-from-lunch request to MyTeam2Go.
func (c *MyTeam2GoClocker) ClockResume(ctx context.Context) error {
	if err := c.Login(ctx); err != nil {
		slog.Error("❌ Error logging in. Impossible to clock resume", "error", err)
		return err
	}

	isReadyTo, err := c.isReadyTo(ctx, actionResume)
	if err != nil {
		slog.Warn("⚠️ Could not verify clock-resume status before attempting", "error", err)
	}
	if !isReadyTo {
		slog.Debug("⏭️ Already clocked back, skipping")
		return nil
	}

	if err := c.submitWorkAssistance(ctx, actionResume); err != nil {
		slog.Error("❌ Clock-resume failed", "error", err)
		return err
	}

	time.Sleep(2 * time.Second)
	isReadyTo, err = c.isReadyTo(ctx, actionClockOut)
	if err != nil {
		return fmt.Errorf("clock-resume submitted but verification failed: %w", err)
	}
	if !isReadyTo {
		return fmt.Errorf("clock-resume submitted but isReadyToClockOut still reports false")
	}

	slog.Debug("✅ Clock-resume submitted successfully")
	return nil
}

// IsHoliday checks if the current day is a holiday (either a bank holiday or a personal holiday).
func (c *MyTeam2GoClocker) IsHoliday(ctx context.Context) bool {
	today := time.Now()

	return c.IsBankHoliday(ctx, today) || c.IsPersonalHoliday(ctx, today)
}

// IsBankHoliday checks if today is an official bank holiday.
// It maintains a cache of bank holidays for the current year, which is reset on January 1st
// (or when the current year's bank holidays are missing). If missing, it fetches the full calendar
// from /pages/employeePortal/calendarEmployee.xhtml?i=0 and extracts all bank holidays.
func (c *MyTeam2GoClocker) IsBankHoliday(ctx context.Context, today time.Time) bool {
	currentYear := today.Year()

	cache := loadHolidayCache()

	if !hasBankHolidaysForYear(cache, currentYear) {
		slog.Info("📅 Bank holidays for current year not found in cache, fetching from calendar", "year", currentYear)
		cache.BankHolidays = nil

		if err := c.Login(ctx); err != nil {
			slog.Error("❌ IsBankHoliday: login failed while trying to fetch calendar", "error", err)
		} else {
			bankHolidays, err := c.fetchAndParseBankHolidays(ctx, currentYear)
			if err != nil {
				slog.Warn("⚠️ IsBankHoliday: failed to fetch bank holidays from calendar", "error", err)
			} else {
				cache.BankHolidays = bankHolidays
				cache = saveHolidayCache(cache)
				slog.Info("💾 Saved bank holidays to cache", "year", currentYear, "count", len(bankHolidays))
			}
		}
	}

	if isBankHolidayInCache(cache, today) {
		slog.Debug("🏖️ IsHoliday: today is a bank holiday (from cache)", "date", today.Format("2006-01-02"))
		return true
	}

	return false
}

// IsPersonalHoliday checks if today is within an approved personal absence period
// (vacaciones, festivo por exceso de horas, permisos, ...). It inspects the approved
// absences shown in the calendar widget on the MyTeam2Go home page.
func (c *MyTeam2GoClocker) IsPersonalHoliday(ctx context.Context, today time.Time) bool {

	if err := c.Login(ctx); err != nil {
		slog.Error("❌ IsHoliday: login failed", "error", err)
		return fallbackToCache("login failed")
	}

	homeURL := c.baseURL + "/home.xhtml"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, homeURL, nil)
	if err != nil {
		slog.Error("❌ IsHoliday: failed to create request", "error", err)
		return fallbackToCache("request creation failed")
	}
	c.setBrowserHeaders(req, c.baseURL+"/")

	resp, err := c.client.Do(req)
	if err != nil {
		slog.Error("❌ IsHoliday: failed to fetch home page", "error", err)
		return fallbackToCache("home page fetch failed")
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			slog.Warn("⚠️ IsHoliday: failed to close response body", "error", err)
		}
	}()
	bodyBytes, _ := io.ReadAll(resp.Body)
	homeHTML := string(bodyBytes)

	// The widget lists every approved personal absence, each with its own label:
	// "Vacaciones del ...", "Festivo por exceso de horas del ...", "Permiso del ...".
	// Match the trailing "del DD/MM/YYYY a DD/MM/YYYY" range, whatever the label is.
	absenceRegex := regexp.MustCompile(`\bdel\s+(\d{2}/\d{2}/\d{4})\s+a\s+(\d{2}/\d{2}/\d{4})`)

	// The calendar section is rendered via a JSF AJAX partial request.
	calendarHTML, err := c.loadCalendarPanel(ctx, homeHTML, homeURL)
	if err != nil {
		slog.Warn("⚠️ IsHoliday: could not load calendar panel via AJAX, falling back to home HTML", "error", err)
		calendarHTML = homeHTML
	}

	matches := absenceRegex.FindAllStringSubmatch(calendarHTML, -1)
	slog.Debug("🏖️ IsHoliday: absence matches found", "count", len(matches), "matches", matches)

	// The MyTeam2Go platform removes an absence from the calendar widget the moment it
	// starts (it becomes "active"), so the web response no longer contains it. We must
	// preserve cached ranges that have not yet expired even when the web stopped listing them.
	existingCache := loadHolidayCache()

	if len(matches) == 0 {
		slog.Debug("📭 IsHoliday: no absence ranges found on web, checking cache", "cacheHolidays", len(existingCache.Holidays))
		isHoliday := isHolidayInCache(existingCache)
		if isHoliday {
			slog.Debug("🏖️ IsHoliday: today is within an absence period (from cache)")
		} else {
			slog.Debug("✅ IsHoliday: no absence period matches today")
		}
		return isHoliday
	}

	// Build updated cache by merging freshly retrieved ranges with the existing cache.
	webRanges := make(map[time.Time]holidayRange)
	for _, m := range matches {
		startDate, err1 := time.ParseInLocation("02/01/2006", m[1], today.Location())
		endDate, err2 := time.ParseInLocation("02/01/2006", m[2], today.Location())
		if err1 != nil || err2 != nil {
			slog.Warn("⚠️ IsHoliday: failed to parse absence dates", "start", m[1], "end", m[2])
			continue
		}
		webRanges[startDate] = holidayRange{Start: startDate, End: endDate}
	}

	mergedMap := make(map[time.Time]holidayRange)
	for _, r := range existingCache.Holidays {
		mergedMap[r.Start] = r
	}
	maps.Copy(mergedMap, webRanges)
	var mergedRanges []holidayRange
	for _, r := range mergedMap {
		mergedRanges = append(mergedRanges, r)
	}
	slog.Debug("🔗 IsHoliday: absences merged with cache", "count", len(mergedRanges), "absences", mergedRanges)

	existingCache.Holidays = mergedRanges
	savedCache := saveHolidayCache(existingCache)
	isHoliday := isHolidayInCache(savedCache)
	if isHoliday {
		slog.Debug("🏖️ IsHoliday: today is within an absence period")
	} else {
		slog.Debug("✅ IsHoliday: no absence period matches today")
	}
	return isHoliday
}

// fetchAndParseBankHolidays retrieves the employee calendar page and extracts all bank holiday
// dates for the specified year by clicking "Ver Calendario>" on home.xhtml.
func (c *MyTeam2GoClocker) fetchAndParseBankHolidays(ctx context.Context, targetYear int) ([]time.Time, error) {
	homeURL := c.baseURL + "/home.xhtml"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, homeURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create home request: %w", err)
	}
	c.setBrowserHeaders(req, c.baseURL+"/")

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch home page: %w", err)
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			slog.Warn("⚠️ fetchAndParseBankHolidays: failed to close home response body", "error", err)
		}
	}()

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read home body: %w", err)
	}
	homeHTML := string(bodyBytes)

	// Extract ViewState
	viewStateRegex := regexp.MustCompile(`name="jakarta\.faces\.ViewState"[^>]*value="([^"]+)"`)
	vsMatches := viewStateRegex.FindStringSubmatch(homeHTML)
	if len(vsMatches) < 2 {
		return nil, fmt.Errorf("could not find ViewState on home page")
	}
	viewState := vsMatches[1]

	// Find the "Ver Calendario" button ID
	// Matches: <a id="(homeForm:j_idt\d+)"[^>]*>Ver Calendario&gt;</a>
	calBtnRegex := regexp.MustCompile(`id="(homeForm:[^"]+)"[^>]*>Ver Calendario(?:&gt;|>)?</a>`)
	calBtnMatches := calBtnRegex.FindStringSubmatch(homeHTML)
	if len(calBtnMatches) < 2 {
		return nil, fmt.Errorf("could not find 'Ver Calendario' link in home page")
	}
	calBtnID := calBtnMatches[1]
	slog.Debug("🔗 Found 'Ver Calendario' link", "buttonID", calBtnID)

	// Send POST simulating PrimeFaces.ab({s:"homeForm:j_idt...", f:"homeForm", p:"homeForm:j_idt..."})
	formData := url.Values{}
	formData.Set("jakarta.faces.partial.ajax", "true")
	formData.Set("jakarta.faces.source", calBtnID)
	formData.Set("jakarta.faces.partial.execute", calBtnID)
	formData.Set("jakarta.faces.partial.render", "@all")
	formData.Set(calBtnID, calBtnID)
	formData.Set("homeForm", "homeForm")
	formData.Set("jakarta.faces.ViewState", viewState)

	postReq, err := http.NewRequestWithContext(ctx, http.MethodPost, homeURL, strings.NewReader(formData.Encode()))
	if err != nil {
		return nil, fmt.Errorf("failed to create click calendar request: %w", err)
	}
	postReq.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
	postReq.Header.Set("Accept", "application/xml, text/xml, */*; q=0.01")
	postReq.Header.Set("Faces-Request", "partial/ajax")
	postReq.Header.Set("X-Requested-With", "XMLHttpRequest")
	c.setBrowserHeaders(postReq, homeURL)

	postResp, err := c.client.Do(postReq)
	if err != nil {
		return nil, fmt.Errorf("failed to execute click calendar request: %w", err)
	}
	defer func() {
		if err := postResp.Body.Close(); err != nil {
			slog.Warn("⚠️ fetchAndParseBankHolidays: failed to close click response body", "error", err)
		}
	}()

	postBytes, err := io.ReadAll(postResp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read click calendar response: %w", err)
	}
	postBody := string(postBytes)

	// Check if the response contains a redirect URL: <redirect url="...">
	redirectRegex := regexp.MustCompile(`<redirect url="([^"]+)"`)
	if redirMatch := redirectRegex.FindStringSubmatch(postBody); len(redirMatch) >= 2 {
		redirectURL := redirMatch[1]
		if !strings.HasPrefix(redirectURL, "http") {
			if !strings.HasPrefix(redirectURL, "/") {
				redirectURL = "/" + redirectURL
			}
			redirectURL = c.baseURL + redirectURL
		}
		slog.Debug("🔄 Following calendar redirect", "url", redirectURL)

		redirReq, err := http.NewRequestWithContext(ctx, http.MethodGet, redirectURL, nil)
		if err != nil {
			return nil, fmt.Errorf("failed to create redirect request: %w", err)
		}
		c.setBrowserHeaders(redirReq, homeURL)

		redirResp, err := c.client.Do(redirReq)
		if err != nil {
			return nil, fmt.Errorf("failed to follow calendar redirect: %w", err)
		}
		defer func() {
			if err := redirResp.Body.Close(); err != nil {
				slog.Warn("⚠️ fetchAndParseBankHolidays: failed to close redirect response body", "error", err)
			}
		}()

		redirBytes, err := io.ReadAll(redirResp.Body)
		if err != nil {
			return nil, fmt.Errorf("failed to read redirect response: %w", err)
		}
		redirHTML := string(redirBytes)
		finalURL := redirResp.Request.URL.String()
		slog.Debug("📄 Calendar page received",
			"htmlLen", len(redirHTML),
			"containsMonth", strings.Contains(redirHTML, "month"),
			"containsYearTitle", strings.Contains(redirHTML, "year-title"),
			"containsCalendar", strings.Contains(strings.ToLower(redirHTML), "calendar"),
			"finalURL", finalURL,
		)

		// Strategy 1 (current MyTeam2Go): the page (or the browser-fired boot call)
		// embeds the calendar events as a JSON array in <input id="dataCalendar" value="...">;
		// the 12-month grid is rendered client-side (bootstrap-year-calendar).
		// Bank holidays are the events flagged isFestives=true.
		if data, err := extractDataCalendarJSON(redirHTML); err == nil {
			if bankHolidays, perr := parseFestiveDates(data, targetYear); perr == nil {
				slog.Info("✅ Bank holidays extracted from embedded dataCalendar JSON", "year", targetYear)
				return bankHolidays, nil
			} else {
				slog.Warn("⚠️ dataCalendar JSON found but no parsable festives", "error", perr)
			}
		}

		// Legacy: the page may carry server-rendered month tables directly.
		if bankHolidays, err := parseCalendarEmployeeHTML(redirHTML, targetYear); err == nil {
			slog.Info("✅ Bank holidays extracted from server-rendered month tables", "year", targetYear)
			return bankHolidays, nil
		}

		// Strategy 2: the page is a JSF shell and the browser fires a boot AJAX call
		// (a:true autoExec, or a function referenced from $(document).ready) that
		// renders the TabView containing the dataCalendar JSON. Replay it.
		slog.Debug("🔎 No dataCalendar JSON in initial HTML, replaying page boot AJAX calls", "finalURL", finalURL)
		payload, bootErr := c.fetchAutoLoadedPanels(ctx, finalURL, redirHTML)
		if bootErr != nil {
			slog.Warn("⚠️ Could not replay page boot AJAX calls", "error", bootErr)
		}
		if payload != "" {
			if data, err := extractDataCalendarJSON(payload); err == nil {
				if bankHolidays, perr := parseFestiveDates(data, targetYear); perr == nil {
					slog.Info("✅ Bank holidays extracted from the boot-call calendar JSON", "year", targetYear)
					return bankHolidays, nil
				} else {
					slog.Warn("⚠️ Boot-call dataCalendar JSON found but no parsable festives", "error", perr)
				}
			}

			// Strategy 3 (legacy fallback): server-rendered month tables, parsed by markup.
			if bankHolidays, err := parseCalendarEmployeeHTML(payload, targetYear); err == nil {
				slog.Info("✅ Bank holidays extracted from auto-loaded calendar panels (legacy markup)")
				return bankHolidays, nil
			}
			if bankHolidays, err := parseCalendarEmployeeHTML(redirHTML+"\n"+payload, targetYear); err == nil {
				slog.Info("✅ Bank holidays extracted from combined calendar content (legacy markup)")
				return bankHolidays, nil
			}
		}

		return nil, fmt.Errorf("could not extract bank holidays: no dataCalendar JSON nor month tables in the calendar page (initial HTML or boot calls)")
	}

	// If no redirect tag was found, parse the response directly (e.g. if the full page or updates were returned)
	slog.Debug("📄 Direct response received", "htmlLen", len(postBody), "containsMonth", strings.Contains(postBody, "month"))
	return parseCalendarEmployeeHTML(postBody, targetYear)
}

// autoLoadCall describes a PrimeFaces.ab AJAX call that a real browser fires when
// the page boots, declared in inline scripts as e.g.:
//
//	loadCalendarEmployee = function() {return PrimeFaces.ab({s:"calendarForm:j_idt900",f:"calendarForm",u:"calendarForm:yearsContent",a:true,pa:arguments[0]});}
//
// and either marked auto-executed (a:true) or invoked from a $(document).ready(...) block.
type autoLoadCall struct {
	source string
	form   string
	update string
}

// pageBootFuncRegex finds functions of the shape
// `name = function() {return PrimeFaces.ab({...});}` allowing nested helper
// functions (onst/onco) inside the options blob. The options end at the first `});`.
var pageBootFuncRegex = regexp.MustCompile(`([A-Za-z_$][\w$]*)\s*=\s*function\s*\(\s*\)\s*\{\s*return\s+PrimeFaces\.ab\(\{(.+?)\}\)`)

// readyBlockRegex finds `$(document).ready(function(){ ... });` boot blocks; the
// zero-argument function calls inside them are the ones fired at page load.
var readyBlockRegex = regexp.MustCompile(`\$\(document\)\.ready\(\s*function\s*\([^)]*\)\s*\{([^{}]{0,600}?)\}`)

var zeroArgCallRegex = regexp.MustCompile(`([A-Za-z_$][\w$]*)\s*\(\s*\)`)

// findPageBootCalls extracts the PrimeFaces.ab functions the browser fires on page
// load: definitions with a:true (autoExecute) or defined functions referenced from
// $(document).ready blocks. Results are kept in document order.
func findPageBootCalls(pageHTML string) []autoLoadCall {
	calledAtBoot := map[string]bool{}
	for _, b := range readyBlockRegex.FindAllStringSubmatch(pageHTML, -1) {
		for _, nm := range zeroArgCallRegex.FindAllStringSubmatch(b[1], -1) {
			calledAtBoot[nm[1]] = true
		}
	}

	var calls []autoLoadCall
	seen := map[string]bool{}
	for _, m := range pageBootFuncRegex.FindAllStringSubmatch(pageHTML, -1) {
		name, opts := m[1], m[2]
		if !strings.Contains(opts, "a:true") && !calledAtBoot[name] {
			continue
		}
		source, form := extractABOpt(opts, "s"), extractABOpt(opts, "f")
		if source == "" || form == "" || seen[name] {
			continue
		}
		seen[name] = true
		calls = append(calls, autoLoadCall{source: source, form: form, update: extractABOpt(opts, "u")})
	}
	return calls
}

// extractABOpt returns the value of an option of a PrimeFaces.ab({...}) call, e.g. extractABOpt(opts, "s").
// Options are matched at the start of the call body or after a comma, so e.g. "s" never matches inside "ps".
func extractABOpt(opts, key string) string {
	m := regexp.MustCompile(`(?:^|,)\s*` + key + `:\s*"([^"]+)"`).FindStringSubmatch(opts)
	if len(m) >= 2 {
		return m[1]
	}
	return ""
}

// fetchAutoLoadedPanels replays the page's auto-executed PrimeFaces.ab AJAX calls
// (the ones a real browser fires at page load) and returns the concatenated
// contents of the returned <update> payloads.
func (c *MyTeam2GoClocker) fetchAutoLoadedPanels(ctx context.Context, pageURL, pageHTML string) (string, error) {
	viewStateRegex := regexp.MustCompile(`name="jakarta\.faces\.ViewState"[^>]*value="([^"]+)"`)
	vsMatches := viewStateRegex.FindStringSubmatch(pageHTML)
	if len(vsMatches) < 2 {
		return "", fmt.Errorf("could not find ViewState on calendar page")
	}
	viewState := vsMatches[1]

	calls := findPageBootCalls(pageHTML)
	if len(calls) == 0 {
		return "", fmt.Errorf("no boot-fired PrimeFaces.ab calls (a:true or $(document).ready) found in calendar page")
	}
	slog.Debug("🤖 Page boot AJAX calls found", "count", len(calls))

	// JSF rotates the ViewState after many partial requests; adopt the newest one
	// when a response carries it (mirrors loadCalendarPanel).
	currentVS := viewState
	vsUpdateRegex := regexp.MustCompile(`<update id="[^"]*ViewState[^"]*"><!\[CDATA\[([^]]+)]]></update>`)

	maxCalls := 4
	if len(calls) > maxCalls {
		calls = calls[:maxCalls]
	}
	var payloads []string
	for i, call := range calls {
		slog.Debug("🤖 Replaying boot call", "source", call.source, "form", call.form, "update", call.update)

		render := call.update
		if render == "" {
			render = "@all"
		}
		data := url.Values{}
		data.Set("jakarta.faces.partial.ajax", "true")
		data.Set("jakarta.faces.source", call.source)
		data.Set("jakarta.faces.partial.execute", call.source)
		data.Set("jakarta.faces.partial.render", render)
		data.Set(call.source, call.source)
		data.Set(call.form, call.form)
		data.Set("jakarta.faces.ViewState", currentVS)

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, pageURL, strings.NewReader(data.Encode()))
		if err != nil {
			return "", fmt.Errorf("failed to create boot call request: %w", err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
		req.Header.Set("Accept", "application/xml, text/xml, */*; q=0.01")
		req.Header.Set("Faces-Request", "partial/ajax")
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		c.setBrowserHeaders(req, pageURL)

		resp, err := c.client.Do(req)
		if err != nil {
			return "", fmt.Errorf("boot call request failed: %w", err)
		}

		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		bodyStr := string(body)
		slog.Debug("📥 Boot call response received", "index", i, "length", len(bodyStr))

		if nv := vsUpdateRegex.FindStringSubmatch(bodyStr); len(nv) >= 2 {
			currentVS = nv[1]
		}
		payloads = append(payloads, extractUpdatePayloads(bodyStr)...)

		// The caller inspects payloads in order; stop firing once the calendar
		// data (dataCalendar JSON) has appeared.
		if strings.Contains(bodyStr, `id="dataCalendar"`) {
			break
		}

		time.Sleep(200 * time.Millisecond)
	}

	if len(payloads) == 0 {
		return "", fmt.Errorf("boot calls returned no payloads")
	}
	return strings.Join(payloads, "\n"), nil
}

// extractUpdatePayloads returns the contents of all <update> blocks of a JSF
// partial-response, unwrapping CDATA sections and unescaping plain XML content.
func extractUpdatePayloads(body string) []string {
	updateRegex := regexp.MustCompile(`(?s)<update id="[^"]*"[^>]*>(.*?)</update>`)
	var out []string
	for _, m := range updateRegex.FindAllStringSubmatch(body, -1) {
		content := strings.TrimSpace(m[1])
		if after, ok := strings.CutPrefix(content, "<![CDATA["); ok {
			content = after
			content = strings.TrimSuffix(content, "]]>")
		} else if content != "" {
			content = html.UnescapeString(content)
		}
		if content != "" {
			out = append(out, content)
		}
	}
	return out
}

// dataCalendarRegex finds the hidden input carrying the calendar events JSON.
// In the HTML the JSON quotes appear escaped (&quot;), so the attribute value
// never contains a raw double quote and can be matched with [^"]*.
var dataCalendarRegex = regexp.MustCompile(`(?s)<input[^>]*id="dataCalendar"[^>]*value="([^"]*)"`)
var dataCalendarRegexAlt = regexp.MustCompile(`(?s)<input[^>]*value="(\[&quot;[^"]*)"[^>]*id="dataCalendar"[^>]*>`)

// extractDataCalendarJSON returns the unescaped JSON array of calendar events
// embedded in the page (or in a partial-response payload).
func extractDataCalendarJSON(body string) (string, error) {
	if m := dataCalendarRegex.FindStringSubmatch(body); len(m) >= 2 {
		return html.UnescapeString(m[1]), nil
	}
	if m := dataCalendarRegexAlt.FindStringSubmatch(body); len(m) >= 2 {
		return html.UnescapeString(m[1]), nil
	}
	return "", fmt.Errorf("could not find the dataCalendar JSON input")
}

// calendarEvent is the subset of the dataCalendar JSON we need.
type calendarEvent struct {
	IsFestives     bool   `json:"isFestives"`
	DateAbsenceIni string `json:"dateAbsenceIni"`
}

var portalDateRegex = regexp.MustCompile(`([A-Za-zÀ-ÿ]{2,12})\s+(\d{1,2}),\s*(\d{4})`)

// portalMonthNames maps month names (English and Spanish, full or abbreviated) to
// their numeric value. The server formats dates with the default (English) locale,
// but both are accepted to stay robust.
var portalMonthNames = map[string]int{
	"jan": 1, "january": 1, "ene": 1, "enero": 1,
	"feb": 2, "february": 2, "febrero": 2,
	"mar": 3, "march": 3, "marzo": 3,
	"apr": 4, "april": 4, "abr": 4, "abril": 4,
	"may": 5, "mayo": 5,
	"jun": 6, "june": 6, "junio": 6,
	"jul": 7, "july": 7, "julio": 7,
	"aug": 8, "august": 8, "ago": 8, "agosto": 8,
	"sep": 9, "sept": 9, "september": 9, "set": 9, "septiembre": 9,
	"oct": 10, "october": 10, "octubre": 10,
	"nov": 11, "november": 11, "noviembre": 11,
	"dec": 12, "december": 12, "dic": 12, "diciembre": 12,
}

// parsePortalDate parses dates like "May 15, 2026, 12:00:00 AM" (or their Spanish
// equivalents) into a date at midnight.
func parsePortalDate(s string) (time.Time, bool) {
	m := portalDateRegex.FindStringSubmatch(s)
	if m == nil {
		return time.Time{}, false
	}
	month, ok := portalMonthNames[strings.ToLower(strings.TrimSpace(m[1]))]
	if !ok {
		return time.Time{}, false
	}
	var day, year int
	if _, err := fmt.Sscanf(m[2], "%d", &day); err != nil {
		return time.Time{}, false
	}
	if _, err := fmt.Sscanf(m[3], "%d", &year); err != nil {
		return time.Time{}, false
	}
	return time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC), true
}

// parseFestiveDates extracts the bank holidays for the target year from the
// dataCalendar JSON: the events flagged isFestives=true (national, autonomous and
// local holidays). Personal absences (vacaciones, permisos...) are ignored here;
// they keep being handled by IsPersonalHoliday.
func parseFestiveDates(rawJSON string, targetYear int) ([]time.Time, error) {
	var events []calendarEvent
	if err := json.Unmarshal([]byte(rawJSON), &events); err != nil {
		return nil, fmt.Errorf("invalid dataCalendar JSON: %w", err)
	}

	loc := time.Now().Location()
	seen := make(map[string]bool)
	festiveYears := make(map[int]bool)
	var bankHolidays []time.Time
	for _, e := range events {
		if !e.IsFestives {
			continue
		}
		d, ok := parsePortalDate(e.DateAbsenceIni)
		if !ok {
			continue
		}
		festiveYears[d.Year()] = true
		if d.Year() != targetYear {
			continue
		}
		// Some festive events may use a date range; the start date is the effective day.
		key := fmt.Sprintf("%04d-%02d-%02d", d.Year(), int(d.Month()), d.Day())
		if seen[key] {
			continue
		}
		seen[key] = true
		bankHolidays = append(bankHolidays, time.Date(targetYear, d.Month(), d.Day(), 0, 0, 0, 0, loc))
	}

	if len(bankHolidays) == 0 {
		// Report the years actually present so a year-range mismatch with the
		// portal is obvious from the log (e.g. portal only offers 2027).
		var years []string
		for y := range festiveYears {
			years = append(years, fmt.Sprintf("%d", y))
		}
		sort.Strings(years)
		return nil, fmt.Errorf("no festive events (isFestives) for year %d in the calendar JSON (festive years present: %s)", targetYear, strings.Join(years, ", "))
	}
	sort.Slice(bankHolidays, func(i, j int) bool { return bankHolidays[i].Before(bankHolidays[j]) })
	return bankHolidays, nil
}

// parseCalendarEmployeeHTML parses the calendar HTML, verifies the active year, and extracts all bank holidays.
// The months are processed in positional order (index 0 = January, ..., index 11 = December),
// making it completely independent of the display language.
// NOTE: kept as a last-resort fallback — the current MyTeam2Go version renders the
// year grid client-side (bootstrap-year-calendar) from the dataCalendar JSON instead.
func parseCalendarEmployeeHTML(html string, targetYear int) ([]time.Time, error) {
	// 1. Verify/find the active year from <th class="year-title">YYYY</th>
	yearRegex := regexp.MustCompile(`<th class="year-title">\s*(\d{4})\s*</th>`)
	yearMatch := yearRegex.FindStringSubmatch(html)
	year := targetYear
	if len(yearMatch) >= 2 {
		var parsedYear int
		if _, err := fmt.Sscanf(yearMatch[1], "%d", &parsedYear); err == nil {
			year = parsedYear
		}
	}

	if year != targetYear {
		slog.Warn("⚠️ Calendar active year differs from target year", "calendarYear", year, "targetYear", targetYear)
	}

	// 2. Extract each month container: <div class="month-container ...">...</div> or <table class="month">
	// We match each month-container or month table with its month-title
	monthRegex := regexp.MustCompile(`(?s)<(?:div|table)[^>]*class="[^"]*month(?:-container)?[^"]*"[^>]*>.*?<th[^>]*class="[^"]*month-title[^"]*"[^>]*>(?:<[^>]+>)*\s*([^<]+)\s*(?:<[^>]+>)*</th>(.*?)</table>`)
	monthMatches := monthRegex.FindAllStringSubmatch(html, -1)
	if len(monthMatches) == 0 {
		// Fallback 1: match <table class="month"> directly
		monthRegex = regexp.MustCompile(`(?s)<table[^>]*class="[^"]*month[^"]*"[^>]*>.*?<th[^>]*class="[^"]*month-title[^"]*"[^>]*>(?:<[^>]+>)*\s*([^<]+)\s*(?:<[^>]+>)*</th>(.*?)</table>`)
		monthMatches = monthRegex.FindAllStringSubmatch(html, -1)
	}
	if len(monthMatches) == 0 {
		// Fallback 2: match <table class="month">...</table> without requiring <th class="month-title">
		fallbackTableRegex := regexp.MustCompile(`(?s)<table[^>]*class="[^"]*month[^"]*"[^>]*>(.*?)</table>`)
		for _, ftm := range fallbackTableRegex.FindAllStringSubmatch(html, -1) {
			monthMatches = append(monthMatches, []string{ftm[0], "", ftm[1]})
		}
	}

	if len(monthMatches) == 0 {
		// Log page title or form names to understand which page this is
		titleRegex := regexp.MustCompile(`(?i)<title>(.*?)</title>`)
		pageTitle := ""
		if tm := titleRegex.FindStringSubmatch(html); len(tm) >= 2 {
			pageTitle = tm[1]
		}
		slog.Warn("⚠️ No calendar month tables found in page",
			"pageTitle", pageTitle,
			"htmlLength", len(html),
			"tableCount", strings.Count(html, "<table"),
			"monthClassCount", strings.Count(html, `class="month`),
			"monthTitleCount", strings.Count(html, "month-title"),
			"styledDayCount", strings.Count(html, "styled-day"),
			"dayContentCount", strings.Count(html, "day-content"),
			"pageBootCalls", len(findPageBootCalls(html)),
			"hasDataCalendar", strings.Contains(html, `id="dataCalendar"`),
			"hasViewState", strings.Contains(html, "jakarta.faces.ViewState"),
		)

		// Search for calendar-header which appeared in the css snippet: .calendar-header .next, .calendar-header .prev
		idx := strings.Index(html, "calendar-header")
		if idx == -1 {
			idx = strings.Index(strings.ToLower(html), "calendar")
		}
		snippet := ""
		if idx != -1 {
			start := idx - 100
			if start < 0 {
				start = 0
			}
			end := idx + 600
			if end > len(html) {
				end = len(html)
			}
			snippet = html[start:end]
		}
		slog.Debug("🔍 Calendar HTML around 'calendar-header' for debugging", "snippet", snippet)
		return nil, fmt.Errorf("no months found in calendar HTML")
	}

	dayRegex := regexp.MustCompile(`(?s)<td[^>]*class="([^"]*styled-day[^"]*)"([^>]*)>.*?<div class="day-content"[^>]*>(\d+)</div>.*?</td>`)

	var bankHolidays []time.Time
	seen := make(map[string]bool)

	loc := time.Now().Location()

	for idx, m := range monthMatches {
		month := time.Month(idx + 1)
		if month > time.December {
			break
		}

		tableBody := m[2]
		dayMatches := dayRegex.FindAllStringSubmatch(tableBody, -1)

		for _, dm := range dayMatches {
			tdAttrs := dm[2]
			dayStr := strings.TrimSpace(dm[3])

			var day int
			if _, err := fmt.Sscanf(dayStr, "%d", &day); err != nil {
				continue
			}

			// Exclude personal requested vacation color: rgb(17, 100, 22)
			// Personal vacations are handled via the vacation widget / "holidays" field.
			if strings.Contains(tdAttrs, "17, 100, 22") || strings.Contains(tdAttrs, "17,100,22") {
				continue
			}

			dateKey := fmt.Sprintf("%04d-%02d-%02d", year, int(month), day)
			if !seen[dateKey] {
				seen[dateKey] = true
				holidayDate := time.Date(year, month, day, 0, 0, 0, 0, loc)
				bankHolidays = append(bankHolidays, holidayDate)
			}
		}
	}

	return bankHolidays, nil
}

// loadCalendarPanel triggers the calendar widget on the MyTeam2Go home page via a JSF
// partial-AJAX request. The browser fires this automatically on page load via the
// JavaScript function loadCalendaryWidget(), which is defined in a <script> tag like:
//
//	<script id="homePartialLoadings:j_idtXXXX">
//	    loadCalendaryWidget = function() {
//	        return PrimeFaces.ab({s:"homePartialLoadings:j_idtXXXX", f:"homePartialLoadings",
//	                              u:"homeForm:calendarWidgetContent", a:true, ...});
//	    }
//	</script>
//
// We extract the dynamic source ID from that script and fire the equivalent POST.
func (c *MyTeam2GoClocker) loadCalendarPanel(ctx context.Context, homeHTML, homeURL string) (string, error) {
	// ViewState helpers (same as in submitWorkAssistance).
	viewStateRegex := regexp.MustCompile(`name="jakarta\.faces\.ViewState"[^>]*value="([^"]+)"`)
	viewStateCDATARegex := regexp.MustCompile(`<update id="[^"]*ViewState[^"]*"><!\[CDATA\[([^]]+)]]></update>`)
	extractViewState := func(body string) string {
		if m := viewStateRegex.FindStringSubmatch(body); len(m) >= 2 {
			return m[1]
		}
		if m := viewStateCDATARegex.FindStringSubmatch(body); len(m) >= 2 {
			return m[1]
		}
		return ""
	}

	viewState := extractViewState(homeHTML)
	if viewState == "" {
		return "", fmt.Errorf("could not find ViewState on home page")
	}

	// Find the source component ID for loadCalendaryWidget.
	// The page contains a script like:
	//   loadCalendaryWidget = function() {return PrimeFaces.ab({s:"homePartialLoadings:j_idtXXXX",...});}
	calendarSrcRegex := regexp.MustCompile(`loadCalendaryWidget\s*=\s*function[^{]*\{[^}]*s:\s*"(homePartialLoadings:[^"]+)"`)
	srcMatches := calendarSrcRegex.FindStringSubmatch(homeHTML)
	if len(srcMatches) < 2 {
		return "", fmt.Errorf("could not find loadCalendaryWidget source ID in home HTML")
	}
	srcID := srcMatches[1]

	menuData := url.Values{}
	menuData.Set("jakarta.faces.partial.ajax", "true")
	menuData.Set("jakarta.faces.source", srcID)
	menuData.Set("jakarta.faces.partial.execute", srcID)
	menuData.Set("jakarta.faces.partial.render", "homeForm:calendarWidgetContent")
	menuData.Set(srcID, srcID)
	menuData.Set("homePartialLoadings", "homePartialLoadings")
	menuData.Set("jakarta.faces.ViewState", viewState)

	menuReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, homeURL, strings.NewReader(menuData.Encode()))
	menuReq.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
	menuReq.Header.Set("Accept", "application/xml, text/xml, */*; q=0.01")
	menuReq.Header.Set("Faces-Request", "partial/ajax")
	menuReq.Header.Set("X-Requested-With", "XMLHttpRequest")
	c.setBrowserHeaders(menuReq, c.baseURL+"/home")

	menuResp, err := c.client.Do(menuReq)
	if err != nil {
		return "", fmt.Errorf("AJAX request for calendar panel failed: %w", err)
	}
	defer func() {
		if err := menuResp.Body.Close(); err != nil {
			slog.Warn("⚠️ loadCalendarPanel: failed to close menu response body", "error", err)
		}
	}()
	menuBytes, _ := io.ReadAll(menuResp.Body)
	return string(menuBytes), nil
}

// submitWorkAssistance executes the full workAssistanceForm flow for the given action:
//  1. GET the home page and extract ViewState.
//  2. POST the topbar "Mi control horario" button to load the workAssistanceForm dialog.
//  3. POST the change event to select the desired option.
//  4. POST "Guardar" to submit the form.
func (c *MyTeam2GoClocker) submitWorkAssistance(ctx context.Context, action workAssistanceAction) error {
	homeURL := c.baseURL + "/home.xhtml"
	homeReferer := c.baseURL + "/home"

	// ── GET home page ─────────────────────────────────────────────────────────
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, homeURL, nil)
	if err != nil {
		return fmt.Errorf("failed to create home request: %w", err)
	}
	c.setBrowserHeaders(req, c.baseURL+"/")

	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("failed to fetch home page: %w", err)
	}
	bodyBytes, _ := io.ReadAll(resp.Body)
	if err := resp.Body.Close(); err != nil {
		slog.Warn("⚠️ submitWorkAssistance: failed to close home response body", "error", err)
	}
	html := string(bodyBytes)

	// ── ViewState helpers ─────────────────────────────────────────────────────
	viewStateRegex := regexp.MustCompile(`name="jakarta\.faces\.ViewState"[^>]*value="([^"]+)"`)
	viewStateCDATARegex := regexp.MustCompile(`<update id="[^"]*ViewState[^"]*"><!\[CDATA\[([^]]+)]]></update>`)

	extractViewState := func(body string) string {
		if m := viewStateRegex.FindStringSubmatch(body); len(m) >= 2 {
			return m[1]
		}
		if m := viewStateCDATARegex.FindStringSubmatch(body); len(m) >= 2 {
			return m[1]
		}
		return ""
	}

	viewState := extractViewState(html)
	if viewState == "" {
		return fmt.Errorf("could not find ViewState on home page")
	}

	// ── Step 1: Click the topbar "Mi control horario" button ─────────────────────
	menuHtml, newViewState, err := c.loadWorkAssistanceMenu(ctx, html, homeURL, viewState)
	if err != nil {
		return err
	}
	if newViewState != "" {
		viewState = newViewState
		slog.Debug("🔄 ViewState updated from menu response")
	}

	// ── Extract Guardar button name ───────────────────────────────────────────
	btnName := ""
	// Match <button name="workAssistanceForm:...">...Guardar...</button> with possible nested tags
	btnRegexText := regexp.MustCompile(`name="(workAssistanceForm:[^"]+)"[^>]*>(?:<[^>]+>)*\s*Guardar\s*<`)
	// Match <input name="workAssistanceForm:..." value="Guardar">
	btnRegexVal := regexp.MustCompile(`name="(workAssistanceForm:[^"]+)"[^>]*value="Guardar"`)

	for _, htmlSource := range []string{menuHtml, html} {
		if btnMatches := btnRegexText.FindStringSubmatch(htmlSource); len(btnMatches) >= 2 {
			btnName = btnMatches[1]
			break
		}
		if btnMatches := btnRegexVal.FindStringSubmatch(htmlSource); len(btnMatches) >= 2 {
			btnName = btnMatches[1]
			break
		}
	}

	if btnName == "" {
		return fmt.Errorf("could not find Guardar button in workAssistanceForm")
	}

	// ── Extract option value ──────────────────────────────────────────────────
	optRegex := regexp.MustCompile(`value="(\d+)"[^>]*>` + regexp.QuoteMeta(action.optionLabel) + `<`)
	optMatches := optRegex.FindStringSubmatch(menuHtml)
	if len(optMatches) < 2 {
		optMatches = optRegex.FindStringSubmatch(html)
		if len(optMatches) < 2 {
			return fmt.Errorf("could not find option '%s'", action.optionLabel)
		}
	}
	optValue := optMatches[1]
	slog.Debug("🔍 Resolved action parameters", "action", action.logVerb, "btnName", btnName, "optionField", action.optionField, "optValue", optValue)

	// ── Step 2: Simulate the change event on the dropdown ─────────────────────
	time.Sleep(300 * time.Millisecond)

	optionComponent := "workAssistanceForm:" + action.optionField
	changeData := url.Values{}
	changeData.Set("jakarta.faces.partial.ajax", "true")
	changeData.Set("jakarta.faces.source", optionComponent)
	changeData.Set("jakarta.faces.partial.execute", optionComponent)
	changeData.Set("jakarta.faces.partial.render", "workAssistanceForm:workAssistanceFormContent")
	changeData.Set("jakarta.faces.behavior.event", "change")
	changeData.Set("jakarta.faces.partial.event", "change")
	changeData.Set("workAssistanceForm", "workAssistanceForm")
	changeData.Set("workAssistanceForm:"+action.optionField+"_input", optValue)
	changeData.Set("workAssistanceForm:locationLatitude", "")
	changeData.Set("workAssistanceForm:locationLongitude", "")
	changeData.Set("workAssistanceForm:locationError", "")
	changeData.Set("jakarta.faces.ViewState", viewState)

	changeReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, homeURL, strings.NewReader(changeData.Encode()))
	changeReq.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
	changeReq.Header.Set("Accept", "application/xml, text/xml, */*; q=0.01")
	changeReq.Header.Set("Faces-Request", "partial/ajax")
	changeReq.Header.Set("X-Requested-With", "XMLHttpRequest")
	c.setBrowserHeaders(changeReq, homeReferer)

	changeResp, err := c.client.Do(changeReq)
	if err != nil {
		return fmt.Errorf("failed to execute change event: %w", err)
	}
	changeBytes, _ := io.ReadAll(changeResp.Body)
	changeHtml := string(changeBytes)
	if err := changeResp.Body.Close(); err != nil {
		slog.Warn("⚠️ submitWorkAssistance: failed to close change response body", "error", err)
	}

	if vs := extractViewState(changeHtml); vs != "" {
		viewState = vs
		slog.Debug("🔄 ViewState updated from change response")
	}

	// NOTE: We intentionally skip the updateLocationForm intermediate request.
	// That call uses ps:true (process @form), which triggers full JSF validation
	// server-side and fails because the bean state isn't ready yet.
	// The browser fires it as a background geolocation update, but the coordinates
	// are also included in the final "Guardar" submit — which is the only one that matters.
	lat, lon, locationErr := humanLocation(c.latitude, c.longitude)

	// ── Step 3: Submit "Guardar" ──────────────────────────────────────────────
	submitData := url.Values{}
	submitData.Set("jakarta.faces.partial.ajax", "true")
	submitData.Set("jakarta.faces.source", btnName)
	submitData.Set("jakarta.faces.partial.execute", "@all")
	submitData.Set("jakarta.faces.partial.render", "workAssistanceForm messages session_messages workAssistanceForm:WAMessagesDialog")
	submitData.Set(btnName, btnName)
	submitData.Set("workAssistanceForm", "workAssistanceForm")
	submitData.Set("workAssistanceForm:"+action.optionField+"_input", optValue)
	submitData.Set("workAssistanceForm:locationLatitude", lat)
	submitData.Set("workAssistanceForm:locationLongitude", lon)
	submitData.Set("workAssistanceForm:locationError", locationErr)
	submitData.Set("jakarta.faces.ViewState", viewState)

	slog.Debug("📤 Submitting Guardar", "action", action.logVerb, "viewState", viewState, "btnName", btnName, "optValue", optValue)

	postReq, err := http.NewRequestWithContext(ctx, http.MethodPost, homeURL, strings.NewReader(submitData.Encode()))
	if err != nil {
		return fmt.Errorf("failed to create submit request: %w", err)
	}
	postReq.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
	postReq.Header.Set("Accept", "application/xml, text/xml, */*; q=0.01")
	postReq.Header.Set("Faces-Request", "partial/ajax")
	postReq.Header.Set("X-Requested-With", "XMLHttpRequest")
	c.setBrowserHeaders(postReq, homeReferer)

	postResp, err := c.client.Do(postReq)
	if err != nil {
		return fmt.Errorf("failed to execute submit request: %w", err)
	}
	defer func() {
		if err := postResp.Body.Close(); err != nil {
			slog.Warn("⚠️ submitWorkAssistance: failed to close post response body", "error", err)
		}
	}()

	respBody, _ := io.ReadAll(postResp.Body)
	respStr := string(respBody)

	if strings.Contains(respStr, "No se ha podido efectuar") {
		return fmt.Errorf("%s rejected by server: no se ha podido efectuar el registro", action.logVerb)
	}

	return nil
}

// Login authenticates the user by sending a POST request to the Login endpoint with username and password credentials.
// It stores the JSESSIONID cookie for session management. Returns an error if Login fails.
func (c *MyTeam2GoClocker) Login(ctx context.Context) error {
	loginURL := c.baseURL + "/j_security_check"

	credentials := url.Values{}
	credentials.Set("username", c.username)
	credentials.Set("password", c.password)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, loginURL, strings.NewReader(credentials.Encode()))
	if err != nil {
		return fmt.Errorf("failed to create login request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	slog.Debug("🔑 Attempting login to MyTeam2Go", "url", loginURL, "username", c.username)

	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("login request failed: %w", err)
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			slog.Warn("⚠️ Login: failed to close response body", "error", err)
		}
	}()

	if strings.Contains(resp.Request.URL.String(), "error=true") {
		return fmt.Errorf("invalid credentials or login failed")
	}

	var token string
	u, err := url.Parse(c.baseURL)
	if err == nil {
		for _, cookie := range c.client.Jar.Cookies(u) {
			if cookie.Name == "JSESSIONID" {
				token = cookie.Value
				break
			}
		}
	}

	if token == "" {
		return fmt.Errorf("login failed: JSESSIONID cookie not found")
	}

	slog.Debug("🔓 Login successful", "JSESSIONID", token)
	return nil
}

// isReadyTo checks if the user is in a state to perform the action by fetching the home page
// and checking whether the action option is present in the form.
func (c *MyTeam2GoClocker) isReadyTo(ctx context.Context, status workAssistanceAction) (bool, error) {
	homeURL := c.baseURL + "/home.xhtml"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, homeURL, nil)
	if err != nil {
		return false, fmt.Errorf("failed to create request: %w", err)
	}
	c.setBrowserHeaders(req, c.baseURL+"/")

	resp, err := c.client.Do(req)
	if err != nil {
		return false, fmt.Errorf("failed to fetch page: %w", err)
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			slog.Warn("⚠️ isReadyTo: failed to close response body", "error", err)
		}
	}()

	bodyBytes, _ := io.ReadAll(resp.Body)
	html := string(bodyBytes)

	isReadyTo := strings.Contains(html, status.optionLabel)
	if !isReadyTo {
		// Try to fetch the work assistance form via AJAX if not found in the initial HTML
		viewStateRegex := regexp.MustCompile(`name="jakarta\.faces\.ViewState"[^>]*value="([^"]+)"`)
		viewStateCDATARegex := regexp.MustCompile(`<update id="[^"]*ViewState[^"]*"><!\[CDATA\[([^]]+)]]></update>`)

		extractViewState := func(body string) string {
			if m := viewStateRegex.FindStringSubmatch(body); len(m) >= 2 {
				return m[1]
			}
			if m := viewStateCDATARegex.FindStringSubmatch(body); len(m) >= 2 {
				return m[1]
			}
			return ""
		}

		viewState := extractViewState(html)
		if viewState != "" {
			if menuHtml, _, err := c.loadWorkAssistanceMenu(ctx, html, homeURL, viewState); err == nil {
				isReadyTo = strings.Contains(menuHtml, status.optionLabel)
			}
		}
	}

	slog.Debug("🔎 Clock status checked", "status", status.optionLabel, "isReadyTo", isReadyTo)
	return isReadyTo, nil
}

// loadWorkAssistanceMenu attempts to load the dynamic work assistance menu via AJAX.
func (c *MyTeam2GoClocker) loadWorkAssistanceMenu(ctx context.Context, html, homeURL, viewState string) (string, string, error) {
	menuRegex := regexp.MustCompile(`id="(topMenuIdForm:menuWork[^"]+)"`)
	menuMatches := menuRegex.FindStringSubmatch(html)
	if len(menuMatches) < 2 {
		return "", "", fmt.Errorf("could not find 'Mi control horario' topbar button")
	}
	menuID := menuMatches[1]
	slog.Debug("🔗 Found topbar menu button", "menuID", menuID)

	menuData := url.Values{}
	menuData.Set("jakarta.faces.partial.ajax", "true")
	menuData.Set("jakarta.faces.source", menuID)
	menuData.Set("jakarta.faces.partial.execute", menuID)
	menuData.Set("jakarta.faces.partial.render", "workAssistanceForm")
	menuData.Set(menuID, menuID)
	menuData.Set("topMenuIdForm", "topMenuIdForm")
	menuData.Set("jakarta.faces.ViewState", viewState)

	menuReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, homeURL, strings.NewReader(menuData.Encode()))
	menuReq.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
	menuReq.Header.Set("Accept", "application/xml, text/xml, */*; q=0.01")
	menuReq.Header.Set("Faces-Request", "partial/ajax")
	menuReq.Header.Set("X-Requested-With", "XMLHttpRequest")
	c.setBrowserHeaders(menuReq, c.baseURL+"/home")

	menuResp, err := c.client.Do(menuReq)
	if err != nil {
		return "", "", fmt.Errorf("failed to click 'Mi control horario': %w", err)
	}
	defer func() {
		if err := menuResp.Body.Close(); err != nil {
			slog.Warn("⚠️ loadWorkAssistanceMenu: failed to close menu response body", "error", err)
		}
	}()
	menuBytes, _ := io.ReadAll(menuResp.Body)
	menuHtml := string(menuBytes)

	viewStateRegex := regexp.MustCompile(`name="jakarta\.faces\.ViewState"[^>]*value="([^"]+)"`)
	viewStateCDATARegex := regexp.MustCompile(`<update id="[^"]*ViewState[^"]*"><!\[CDATA\[([^]]+)]]></update>`)

	extractViewState := func(body string) string {
		if m := viewStateRegex.FindStringSubmatch(body); len(m) >= 2 {
			return m[1]
		}
		if m := viewStateCDATARegex.FindStringSubmatch(body); len(m) >= 2 {
			return m[1]
		}
		return ""
	}

	newViewState := extractViewState(menuHtml)
	return menuHtml, newViewState, nil
}

// setBrowserHeaders adds common browser headers to a request to avoid bot detection.
func (c *MyTeam2GoClocker) setBrowserHeaders(req *http.Request, referer string) {
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/148.0.0.0 Safari/537.36")
	req.Header.Set("Accept-Language", "es-ES,es;q=0.9,en;q=0.8")
	req.Header.Set("Origin", c.baseURL)
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
}
