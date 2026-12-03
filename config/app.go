package config

import (
	"errors"
	"log/slog"

	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/helper"
	"github.com/vyerru/lapor-kampus/middleware"
	"github.com/vyerru/lapor-kampus/route"
)

// NewApp merakit Fiber lengkap: konfigurasi server, middleware global, route,
// dan error handler. Arah dependensi tetap main → config → route → middleware
// → helper, sehingga config boleh memanggil route dan middleware.
func NewApp(logger *slog.Logger, deps route.Dependencies) *fiber.App {
	app := fiber.New(fiber.Config{
		AppName:      GetEnv("APP_NAME", "LaporKampus"),
		ErrorHandler: newErrorHandler(logger),
		BodyLimit:    1 * 1024 * 1024,
	})

	middleware.Register(app, logger, GetEnv("ALLOWED_ORIGINS", "http://localhost:5173"))
	route.Register(app, deps)

	return app
}

// newErrorHandler adalah satu-satunya tempat error diterjemahkan menjadi HTTP.
func newErrorHandler(logger *slog.Logger) fiber.ErrorHandler {
	return func(c *fiber.Ctx, err error) error {
		requestID, _ := c.Locals("requestid").(string)
		if requestID == "" {
			requestID = c.Get("X-Request-ID")
		}

		status := fiber.StatusInternalServerError
		code := helper.CodeInternal
		message := "terjadi kesalahan pada server"
		var fields map[string]string

		var appErr *helper.AppError
		var fiberErr *fiber.Error
		switch {
		case errors.As(err, &appErr):
			status = appErr.Status
			code = appErr.Code
			message = appErr.Message
			fields = appErr.Fields
		case errors.As(err, &fiberErr):
			status, code, message = mapFiberError(fiberErr)
		}

		if status >= fiber.StatusInternalServerError {
			logger.Error("request_failed",
				slog.String("request_id", requestID),
				slog.String("path", c.Path()),
				slog.String("code", code),
				slog.Int("status", status),
				slog.String("error", err.Error()))
		} else {
			logger.Warn("request_rejected",
				slog.String("request_id", requestID),
				slog.String("path", c.Path()),
				slog.String("code", code),
				slog.Int("status", status))
		}

		return c.Status(status).JSON(model.ErrorResponse{
			Success:   false,
			Code:      code,
			Message:   message,
			Fields:    fields,
			RequestID: requestID,
		})
	}
}

// mapFiberError memetakan error bawaan Fiber ke kode yang diizinkan PRD.
// Status 405 dan 413 memakai BAD_REQUEST karena PRD belum mencantumkan kode
// khusus untuk keduanya.
func mapFiberError(err *fiber.Error) (int, string, string) {
	switch err.Code {
	case fiber.StatusNotFound:
		return err.Code, helper.CodeNotFound, "endpoint tidak ditemukan"
	case fiber.StatusUnauthorized:
		return err.Code, helper.CodeUnauthorized, err.Message
	case fiber.StatusForbidden:
		return err.Code, helper.CodeForbidden, err.Message
	case fiber.StatusConflict:
		return err.Code, helper.CodeConflict, err.Message
	case fiber.StatusUnsupportedMediaType:
		return err.Code, helper.CodeUnsupportedMedia, err.Message
	case fiber.StatusUnprocessableEntity:
		return err.Code, helper.CodeValidation, err.Message
	case fiber.StatusTooManyRequests:
		return err.Code, helper.CodeTooManyRequests, err.Message
	case fiber.StatusServiceUnavailable:
		return err.Code, helper.CodeServiceUnavailable, err.Message
	}

	if err.Code >= fiber.StatusBadRequest && err.Code < fiber.StatusInternalServerError {
		return err.Code, helper.CodeBadRequest, err.Message
	}
	return fiber.StatusInternalServerError, helper.CodeInternal, "terjadi kesalahan pada server"
}
