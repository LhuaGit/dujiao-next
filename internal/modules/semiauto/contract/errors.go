package contract

import "errors"

var (
	ErrChannelNotFound         = errors.New("semiauto channel not found")
	ErrChannelInvalid          = errors.New("semiauto channel config invalid")
	ErrChannelDisabled         = errors.New("semiauto channel disabled")
	ErrChannelCookieMissing    = errors.New("semiauto channel cookie not configured")
	ErrTaskNotFound            = errors.New("semiauto task not found")
	ErrOrderNotFound           = errors.New("order not found")
	ErrOrderItemNotEligible    = errors.New("order item is not a semiauto fulfillment item")
	ErrOrderStatusInvalid      = errors.New("order status cannot bind semiauto task")
	ErrExternalOrderRefInvalid = errors.New("external upstream order id or url invalid")
	ErrAuthExpired             = errors.New("semiauto upstream cookie expired")
	ErrShieldBlocked           = errors.New("semiauto upstream anti-bot shield blocked")
	ErrUpstreamOrderNotFound   = errors.New("semiauto upstream order not found")
	ErrUpstreamUnavailable     = errors.New("semiauto upstream unavailable")
	ErrUpstreamRejected        = errors.New("semiauto upstream rejected request")
)
