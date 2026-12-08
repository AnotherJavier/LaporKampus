package helper

import (
	"fmt"

	"github.com/gofiber/fiber/v2"
)

const (
	CodeValidation         = "VALIDATION_ERROR"
	CodeBadRequest         = "BAD_REQUEST"
	CodeUnauthorized       = "UNAUTHORIZED"
	CodeForbidden          = "FORBIDDEN"
	CodeNotFound           = "NOT_FOUND"
	CodeConflict           = "CONFLICT"
	CodeInvalidTransition  = "INVALID_TRANSITION"
	CodeAgentCapacity      = "AGENT_CAPACITY_EXCEEDED"
	CodeEscalationCooldown = "ESCALATION_COOLDOWN"
	CodeUnsupportedMedia   = "UNSUPPORTED_MEDIA_TYPE"
	CodeNotAcceptable      = "NOT_ACCEPTABLE"
	CodeTooManyRequests    = "TOO_MANY_REQUESTS"
	CodeRateLimited        = "RATE_LIMITED"
	CodeInternal           = "INTERNAL_ERROR"
	CodeServiceUnavailable = "SERVICE_UNAVAILABLE"
)

// AppError adalah error yang membawa status HTTP, kode mesin, dan pesan
// yang aman ditampilkan ke client. Error handler terpusat memetakannya.
type AppError struct {
	Status  int
	Code    string
	Message string
	Fields  map[string]string
	cause   error
}

func (e *AppError) Error() string {
	if e.cause != nil {
		return fmt.Sprintf("%s: %s: %v", e.Code, e.Message, e.cause)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func (e *AppError) Unwrap() error { return e.cause }

func BadRequest(message string) *AppError {
	return &AppError{Status: fiber.StatusBadRequest, Code: CodeBadRequest, Message: message}
}

func Unauthorized(message string) *AppError {
	return &AppError{Status: fiber.StatusUnauthorized, Code: CodeUnauthorized, Message: message}
}

func Forbidden(message string) *AppError {
	return &AppError{Status: fiber.StatusForbidden, Code: CodeForbidden, Message: message}
}

func NotFound(message string) *AppError {
	return &AppError{Status: fiber.StatusNotFound, Code: CodeNotFound, Message: message}
}

func Conflict(message string) *AppError {
	return &AppError{Status: fiber.StatusConflict, Code: CodeConflict, Message: message}
}

// InvalidTransition dipakai mesin status tiket saat transisi tidak diizinkan
// oleh PRD §7. Status HTTP 422 mengikuti FR-08.
func InvalidTransition(message string) *AppError {
	return &AppError{
		Status: fiber.StatusUnprocessableEntity, Code: CodeInvalidTransition, Message: message,
	}
}

// AgentCapacityExceeded dipakai saat penugasan akan melewati kuota agen.
// Status 409 dipilih karena permintaan bertabrakan dengan keadaan sumber daya.
func AgentCapacityExceeded(message string) *AppError {
	return &AppError{
		Status: fiber.StatusConflict, Code: CodeAgentCapacity, Message: message,
	}
}

// EscalationCooldown dipakai saat eskalasi diminta dalam jendela cooldown
// (otomatis 24 jam, manual 1 jam) sesuai FR-11. Status 409 karena permintaan
// bertabrakan dengan keadaan tiket, bukan karena input salah.
func EscalationCooldown(message string) *AppError {
	return &AppError{
		Status: fiber.StatusConflict, Code: CodeEscalationCooldown, Message: message,
	}
}

func Validation(fields map[string]string) *AppError {
	return &AppError{
		Status: fiber.StatusUnprocessableEntity, Code: CodeValidation,
		Message: "validasi gagal", Fields: fields,
	}
}

func NotAcceptable(message string) *AppError {
	return &AppError{
		Status: fiber.StatusNotAcceptable, Code: CodeNotAcceptable, Message: message,
	}
}

func Internal(cause error) *AppError {
	return &AppError{
		Status: fiber.StatusInternalServerError, Code: CodeInternal,
		Message: "terjadi kesalahan pada server", cause: cause,
	}
}

func UnsupportedMediaType(message string) *AppError {
	return &AppError{Status: fiber.StatusUnsupportedMediaType, Code: CodeUnsupportedMedia, Message: message}
}

func TooManyRequests(message string) *AppError {
	return &AppError{Status: fiber.StatusTooManyRequests, Code: CodeTooManyRequests, Message: message}
}

// RateLimited dipakai F13. Kontrak menyebut kode RATE_LIMITED, sementara
// kode TOO_MANY_REQUESTS dipertahankan untuk kompatibilitas pemanggil lama.
func RateLimited(message string) *AppError {
	return &AppError{Status: fiber.StatusTooManyRequests, Code: CodeRateLimited, Message: message}
}

func ServiceUnavailable(message string) *AppError {
	return &AppError{Status: fiber.StatusServiceUnavailable, Code: CodeServiceUnavailable, Message: message}
}

// NewError dipakai bila sebuah kegagalan butuh kode yang lebih spesifik
// daripada kode umum di atas.
func NewError(status int, code, message string) *AppError {
	return &AppError{Status: status, Code: code, Message: message}
}
