package route

import (
	"context"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/readpref"

	"github.com/vyerru/lapor-kampus/helper"
	"github.com/vyerru/lapor-kampus/middleware"
)

// Dependencies adalah kumpulan hal yang dibutuhkan handler.
// route tidak mengimpor config (config mengimpor route), jadi nilai seperti
// nama aplikasi dan versi diteruskan dari main.
type Dependencies struct {
	Pool         *pgxpool.Pool
	Mongo        *mongo.Client
	JWT          *helper.JWTManager
	Permissions  *helper.PermissionSet
	Auth         AuthHandler
	Category     CategoryHandler
	Ticket       TicketHandler
	User         UserHandler
	Message      MessageHandler
	CSAT         CSATHandler
	Notification NotificationHandler
	Escalation   EscalationHandler
	Dashboard    DashboardHandler
	RateLimiter  *middleware.RateLimiter

	AppName string
	Env     string
	Version string
	Commit  string
}

func Register(app *fiber.App, deps Dependencies) {
	api := app.Group("/api/v1")
	// Global limiter dipasang sebelum route agar semua endpoint terkena
	// kebijakan 300/menit (user) atau 60/menit (IP). Limiter sendiri
	// mengecualikan /health dan /readyz.
	api.Use(deps.RateLimiter.Global())

	api.Get("/health", healthCheck(deps))
	api.Get("/readyz", readinessCheck(deps))

	registerAuth(api, deps)
	registerCategories(api, deps)
	registerTickets(api, deps)
	registerUsers(api, deps)
	registerMessages(api, deps)
	registerCSAT(api, deps)
	registerNotifications(api, deps)
	registerEscalations(api, deps)
	registerDashboard(api, deps)
}

// healthCheck hanya menjawab "proses ini hidup" — tidak menyentuh dependency.
func healthCheck(deps Dependencies) fiber.Handler {
	return func(c *fiber.Ctx) error {
		return helper.Success(c, fiber.StatusOK, "aplikasi sehat", fiber.Map{
			"service": deps.AppName,
			"env":     deps.Env,
			"version": deps.Version,
			"commit":  deps.Commit,
			"time":    time.Now().UTC().Format(time.RFC3339),
		})
	}
}

// readinessCheck menjawab "apakah dependency siap melayani trafik".
func readinessCheck(deps Dependencies) fiber.Handler {
	return func(c *fiber.Ctx) error {
		ctx, cancel := context.WithTimeout(c.UserContext(), 2*time.Second)
		defer cancel()

		if deps.Pool != nil {
			if err := deps.Pool.Ping(ctx); err != nil {
				return helper.ServiceUnavailable("postgres belum siap")
			}
		}
		if deps.Mongo != nil {
			if err := deps.Mongo.Ping(ctx, readpref.Primary()); err != nil {
				return helper.ServiceUnavailable("mongodb belum siap")
			}
		}

		return helper.Success(c, fiber.StatusOK, "semua dependency siap", fiber.Map{
			"postgres": deps.Pool != nil,
			"mongodb":  deps.Mongo != nil,
			"time":     time.Now().UTC().Format(time.RFC3339),
		})
	}
}
