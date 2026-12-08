package service

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/repository"
	"github.com/vyerru/lapor-kampus/helper"
)

const (
	// DefaultDashboardTimezone adalah zona waktu acuan default untuk pemotongan
	// batas hari laporan dasbor saat APP_TIMEZONE tidak disetel.
	DefaultDashboardTimezone = "Asia/Jakarta"

	defaultDashboardDays  = 30
	maxDashboardRangeDays = 366
)

// LoadDashboardTimezone memvalidasi nama zona waktu IANA saat startup.
func LoadDashboardTimezone(tzName string) (*time.Location, error) {
	trimmed := strings.TrimSpace(tzName)
	if trimmed == "" {
		trimmed = DefaultDashboardTimezone
	}
	loc, err := time.LoadLocation(trimmed)
	if err != nil {
		return nil, fmt.Errorf("APP_TIMEZONE tidak valid (%q): %w", trimmed, err)
	}
	return loc, nil
}

// DashboardService mengelola endpoint laporan kepatuhan SLA dan kinerja agen.
type DashboardService struct {
	dashboard repository.DashboardRepository
	csat      repository.CSATRepository
	loc       *time.Location
	now       func() time.Time
}

// NewDashboardService membuat instance DashboardService dengan zona waktu tervalidasi.
func NewDashboardService(
	dashboard repository.DashboardRepository,
	csat repository.CSATRepository,
	loc *time.Location,
) *DashboardService {
	if loc == nil {
		loaded, err := time.LoadLocation(DefaultDashboardTimezone)
		if err != nil {
			loaded = time.FixedZone("WIB", 7*3600)
		}
		loc = loaded
	}
	return &DashboardService{
		dashboard: dashboard,
		csat:      csat,
		loc:       loc,
		now:       time.Now,
	}
}

type parsedDashboardQuery struct {
	filter model.DashboardFilter
	csatTo time.Time
	now    time.Time
}

// Summary menangani GET /api/v1/dashboard/summary.
func (s *DashboardService) Summary(c *fiber.Ctx) error {
	parsed, err := s.parseQuery(c)
	if err != nil {
		return err
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	summary, err := s.dashboard.Summary(ctx, parsed.filter, parsed.now)
	if err != nil {
		return helper.Internal(err)
	}

	if s.csat != nil {
		csatStats, err := s.csat.Stats(ctx, parsed.filter.From, parsed.csatTo)
		if err != nil {
			return helper.Internal(err)
		}
		summary.CSAT = csatStats
	}

	summary.Range = model.DashboardRange{
		From:     parsed.filter.From,
		To:       parsed.filter.To,
		Timezone: s.loc.String(),
	}

	return helper.Success(c, fiber.StatusOK, "ringkasan dasbor SLA", summary)
}

// Agents menangani GET /api/v1/dashboard/agents.
func (s *DashboardService) Agents(c *fiber.Ctx) error {
	parsed, err := s.parseQuery(c)
	if err != nil {
		return err
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	agents, err := s.dashboard.Agents(ctx, parsed.filter)
	if err != nil {
		return helper.Internal(err)
	}
	if agents == nil {
		agents = make([]model.AgentPerformance, 0)
	}

	return helper.Success(c, fiber.StatusOK, "laporan kinerja agen", agents)
}

func (s *DashboardService) parseQuery(c *fiber.Ctx) (parsedDashboardQuery, error) {
	now := s.now().UTC()
	nowInLoc := now.In(s.loc)

	todayStart := time.Date(nowInLoc.Year(), nowInLoc.Month(), nowInLoc.Day(), 0, 0, 0, 0, s.loc)
	nextDayStart := todayStart.AddDate(0, 0, 1)

	to := nextDayStart.Add(-time.Microsecond).UTC()
	csatTo := nextDayStart.UTC()
	toProvided := false

	if rawTo := strings.TrimSpace(c.Query("to")); rawTo != "" {
		parsedTo, parsedCSATTo, err := parseDashboardTo(rawTo, s.loc)
		if err != nil {
			return parsedDashboardQuery{}, helper.BadRequest("format parameter to tidak valid, gunakan YYYY-MM-DD atau RFC3339")
		}
		to = parsedTo
		csatTo = parsedCSATTo
		toProvided = true
	}

	var from time.Time
	if rawFrom := strings.TrimSpace(c.Query("from")); rawFrom != "" {
		parsedFrom, err := parseDashboardFrom(rawFrom, s.loc)
		if err != nil {
			return parsedDashboardQuery{}, helper.BadRequest("format parameter from tidak valid, gunakan YYYY-MM-DD atau RFC3339")
		}
		from = parsedFrom
	} else if toProvided {
		toInLoc := to.In(s.loc)
		toDayStart := time.Date(toInLoc.Year(), toInLoc.Month(), toInLoc.Day(), 0, 0, 0, 0, s.loc)
		from = toDayStart.AddDate(0, 0, -(defaultDashboardDays - 1)).UTC()
	} else {
		from = todayStart.AddDate(0, 0, -(defaultDashboardDays - 1)).UTC()
	}

	if from.After(to) {
		return parsedDashboardQuery{}, helper.Validation(map[string]string{
			"range": "tanggal from tidak boleh lebih besar dari to",
		})
	}
	if to.Sub(from) > maxDashboardRangeDays*24*time.Hour {
		return parsedDashboardQuery{}, helper.Validation(map[string]string{
			"range": "rentang laporan maksimal 366 hari",
		})
	}

	filter := model.DashboardFilter{
		From: from,
		To:   to,
	}

	if rawPriority := strings.TrimSpace(c.Query("priority")); rawPriority != "" {
		priority := model.TicketPriority(strings.ToUpper(rawPriority))
		if !validTicketPriority(priority) {
			return parsedDashboardQuery{}, helper.BadRequest("priority tidak valid")
		}
		filter.Priority = &priority
	}

	if rawCat := strings.TrimSpace(c.Query("category_id")); rawCat != "" {
		catID, err := strconv.Atoi(rawCat)
		if err != nil || catID < 1 {
			return parsedDashboardQuery{}, helper.BadRequest("category_id harus berupa angka positif")
		}
		filter.CategoryID = &catID
	}

	return parsedDashboardQuery{
		filter: filter,
		csatTo: csatTo,
		now:    now,
	}, nil
}

func parseDashboardFrom(raw string, loc *time.Location) (time.Time, error) {
	if d, err := time.ParseInLocation(time.DateOnly, raw, loc); err == nil {
		return d.UTC(), nil
	}
	if ts, err := time.Parse(time.RFC3339, raw); err == nil {
		return ts.UTC(), nil
	}
	return time.Time{}, fmt.Errorf("invalid from %q", raw)
}

func parseDashboardTo(raw string, loc *time.Location) (time.Time, time.Time, error) {
	if d, err := time.ParseInLocation(time.DateOnly, raw, loc); err == nil {
		nextDay := d.AddDate(0, 0, 1)
		inclusiveEnd := nextDay.Add(-time.Microsecond).UTC()
		exclusiveEnd := nextDay.UTC()
		return inclusiveEnd, exclusiveEnd, nil
	}
	if ts, err := time.Parse(time.RFC3339, raw); err == nil {
		utc := ts.UTC()
		return utc, utc.Add(time.Microsecond), nil
	}
	return time.Time{}, time.Time{}, fmt.Errorf("invalid to %q", raw)
}
