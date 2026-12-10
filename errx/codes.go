// Package errx defines the structured, transport-agnostic error taxonomy shared
// across tix SaaS services, distributed worker nodes, platform SPI adapters,
// and MyGo frontend clients.
package errx

import "net/http"

// Code represents a stable machine-readable error classification.
type Code string

const (
	// General & API error codes.
	CodeInvalidArgument  Code = "INVALID_ARGUMENT"
	CodeNotFound         Code = "NOT_FOUND"
	CodeAlreadyExists    Code = "ALREADY_EXISTS"
	CodeUnauthenticated  Code = "UNAUTHENTICATED"
	CodePermissionDenied Code = "PERMISSION_DENIED"
	CodeConflict         Code = "CONFLICT"
	CodeCanceled         Code = "CANCELED"
	CodeTimeout          Code = "TIMEOUT"
	CodeUnavailable      Code = "UNAVAILABLE"
	CodeUnsupported      Code = "UNSUPPORTED"
	CodeInternal         Code = "INTERNAL"

	// Multi-tenant SaaS & rate control codes.
	CodeRateLimited     Code = "RATE_LIMITED"
	CodeQuotaExceeded   Code = "QUOTA_EXCEEDED"
	CodePlanRestricted  Code = "PLAN_RESTRICTED"
	CodeTenantSuspended Code = "TENANT_SUSPENDED"

	// Distributed cluster & lease coordination codes.
	CodeNodeOffline   Code = "NODE_OFFLINE"
	CodeLeaseExpired  Code = "LEASE_EXPIRED"
	CodeFenceRejected Code = "FENCE_REJECTED"

	// Ticket & shop platform SPI domain codes.
	CodeStockOut            Code = "STOCK_OUT"
	CodeSaleNotStarted      Code = "SALE_NOT_STARTED"
	CodeSaleEnded           Code = "SALE_ENDED"
	CodeSessionExpired      Code = "SESSION_EXPIRED"
	CodeChallengeRequired   Code = "CHALLENGE_REQUIRED"
	CodeOrderLimitReached   Code = "ORDER_LIMIT_REACHED"
	CodeDuplicateOrder      Code = "DUPLICATE_ORDER"
	CodePriceChanged        Code = "PRICE_CHANGED"
	CodePlatformMaintenance Code = "PLATFORM_MAINTENANCE"
	CodePlatformRejected    Code = "PLATFORM_REJECTED"
	CodeProxyBlocked        Code = "PROXY_BLOCKED"
)

// RetryClass instructs task engines, HTTP middleware, and worker schedulers how
// to recover from an error without coupling to provider-specific error text.
type RetryClass string

const (
	RetryNever          RetryClass = "never"
	RetryImmediate      RetryClass = "immediate"
	RetryBackoff        RetryClass = "backoff"
	RetryReauth         RetryClass = "reauth"
	RetrySwitchProxy    RetryClass = "switch_proxy"
	RetrySolveChallenge RetryClass = "solve_challenge"
)

// DefaultRetryClass maps a Code to its canonical default recovery action.
func DefaultRetryClass(code Code) RetryClass {
	switch code {
	case CodeTimeout, CodeUnavailable, CodeRateLimited, CodePlatformMaintenance, CodeStockOut, CodeSaleNotStarted:
		return RetryBackoff
	case CodeSessionExpired:
		return RetryReauth
	case CodeProxyBlocked:
		return RetrySwitchProxy
	case CodeChallengeRequired:
		return RetrySolveChallenge
	default:
		return RetryNever
	}
}

// DefaultHTTPStatus maps a Code to a sensible HTTP status code for REST gateways.
func DefaultHTTPStatus(code Code) int {
	switch code {
	case CodeInvalidArgument:
		return http.StatusBadRequest
	case CodeUnauthenticated, CodeSessionExpired:
		return http.StatusUnauthorized
	case CodePermissionDenied, CodePlanRestricted, CodeTenantSuspended:
		return http.StatusForbidden
	case CodeNotFound:
		return http.StatusNotFound
	case CodeAlreadyExists, CodeConflict, CodeDuplicateOrder, CodeFenceRejected, CodeLeaseExpired, CodePriceChanged:
		return http.StatusConflict
	case CodeStockOut, CodeSaleNotStarted, CodeSaleEnded, CodeOrderLimitReached, CodePlatformRejected:
		return http.StatusUnprocessableEntity
	case CodeChallengeRequired:
		return http.StatusPreconditionRequired
	case CodeRateLimited, CodeQuotaExceeded, CodeProxyBlocked:
		return http.StatusTooManyRequests
	case CodeCanceled:
		return 499 // Client Closed Request convention
	case CodeUnsupported:
		return http.StatusNotImplemented
	case CodeUnavailable, CodeNodeOffline, CodePlatformMaintenance:
		return http.StatusServiceUnavailable
	case CodeTimeout:
		return http.StatusGatewayTimeout
	default:
		return http.StatusInternalServerError
	}
}
