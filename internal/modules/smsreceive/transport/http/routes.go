package smsreceivehttp

import "github.com/gin-gonic/gin"

// RegisterAdminRoutes 注册后台自动接码管理路由。
func RegisterAdminRoutes(admin gin.IRoutes, handler *AdminHandler) {
	admin.GET("/sms/presets", handler.GetPresets)
	admin.GET("/sms/providers", handler.ListProviders)
	admin.GET("/sms/providers/:id", handler.GetProvider)
	admin.POST("/sms/providers", handler.CreateProvider)
	admin.PUT("/sms/providers/:id", handler.UpdateProvider)
	admin.DELETE("/sms/providers/:id", handler.DeleteProvider)
	admin.POST("/sms/providers/:id/test", handler.TestProvider)
	admin.GET("/sms/providers/:id/countries", handler.GetProviderCountries)
	admin.GET("/sms/products/:product_id/binding", handler.GetProductBinding)
	admin.PUT("/sms/products/:product_id/binding", handler.UpsertProductBinding)
	admin.POST("/sms/products/:product_id/sync-skus", handler.SyncProductCountrySKUs)
	admin.POST("/sms/products/:product_id/sync-tiers", handler.SyncProductDynamicTiers)
	admin.GET("/sms/sessions", handler.ListSessions)
	admin.GET("/sms/sessions/:id", handler.GetSession)
	admin.POST("/sms/sessions/:id/poll", handler.PollSession)
	admin.POST("/sms/sessions/:id/retry", handler.RetrySession)
	admin.POST("/sms/sessions/:id/cancel", handler.CancelSession)
}

// RegisterUserRoutes 注册前台会员自动接码路由。
func RegisterUserRoutes(user gin.IRoutes, handler *StorefrontHandler) {
	user.GET("/orders/:order_no/sms-sessions", handler.ListUserOrderSessions)
	user.POST("/orders/:order_no/sms-sessions/:session_id/poll", handler.PollUserSession)
	user.POST("/orders/:order_no/sms-sessions/:session_id/switch", handler.SwitchUserSession)
	user.POST("/orders/:order_no/sms-sessions/:session_id/cancel", handler.CancelUserSession)
}

// RegisterGuestReadRoutes 注册前台游客接码只读路由。
func RegisterGuestReadRoutes(guestRead gin.IRoutes, handler *StorefrontHandler) {
	guestRead.GET("/orders/:order_no/sms-sessions", handler.ListGuestOrderSessions)
}

// RegisterGuestWriteRoutes 注册前台游客接码交互路由。
func RegisterGuestWriteRoutes(guestWrite gin.IRoutes, handler *StorefrontHandler) {
	guestWrite.POST("/orders/:order_no/sms-sessions/:session_id/poll", handler.PollGuestSession)
	guestWrite.POST("/orders/:order_no/sms-sessions/:session_id/switch", handler.SwitchGuestSession)
	guestWrite.POST("/orders/:order_no/sms-sessions/:session_id/cancel", handler.CancelGuestSession)
}
