package http

import "github.com/gin-gonic/gin"

// RegisterAdminRoutes 注册管理后台半自动直充渠道与订单关联任务路由。
func RegisterAdminRoutes(group gin.IRoutes, handler *AdminHandler) {
	if group == nil || handler == nil {
		return
	}
	group.GET("/semiauto/channels", handler.ListChannels)
	group.PUT("/semiauto/channels/:channel_type", handler.UpsertChannel)
	group.POST("/semiauto/channels/:channel_type/test", handler.TestChannel)

	group.GET("/semiauto/orders/:order_id/tasks", handler.GetOrderTasks)
	group.POST("/semiauto/orders/:order_id/bind", handler.BindOrderTask)
	group.POST("/semiauto/tasks/:id/sync", handler.SyncTask)
	group.POST("/semiauto/tasks/:id/confirm-upstream", handler.ConfirmUpstreamDelivery)
}
