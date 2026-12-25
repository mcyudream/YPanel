package api

import (
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/ypanel/core/internal/service"
	"github.com/ypanel/shared/dto"
)

// CronAPI 计划任务接口。
type CronAPI struct {
	Cron *service.Cron
}

func (a *CronAPI) List(c *gin.Context) {
	page, size := pageParams(c)
	out, err := a.Cron.ListTasks(c.Request.Context(), c.Query("search"), page, size)
	if err != nil {
		respErr(c, err)
		return
	}
	respOK(c, out)
}

func (a *CronAPI) Create(c *gin.Context) {
	req, ok := bind[dto.CronTaskCreateReq](c)
	if !ok {
		return
	}
	row, err := a.Cron.CreateTask(c.Request.Context(), *req)
	if err != nil {
		respErr(c, err)
		return
	}
	respOK(c, row)
}

func (a *CronAPI) Update(c *gin.Context) {
	id, err := idParam(c)
	if err != nil {
		respErr(c, err)
		return
	}
	req, ok := bind[dto.CronTaskUpdateReq](c)
	if !ok {
		return
	}
	row, err := a.Cron.UpdateTask(c.Request.Context(), id, *req)
	if err != nil {
		respErr(c, err)
		return
	}
	respOK(c, row)
}

func (a *CronAPI) Delete(c *gin.Context) {
	id, err := idParam(c)
	if err == nil {
		err = a.Cron.DeleteTask(c.Request.Context(), id)
	}
	if err != nil {
		respErr(c, err)
		return
	}
	respOK(c, struct{}{})
}

func (a *CronAPI) Run(c *gin.Context) {
	id, err := idParam(c)
	if err != nil {
		respErr(c, err)
		return
	}
	row, err := a.Cron.RunTaskNow(c.Request.Context(), id)
	if err != nil {
		respErr(c, err)
		return
	}
	respOK(c, gin.H{"runId": row.ID})
}

func (a *CronAPI) Logs(c *gin.Context) {
	page, size := pageParams(c)
	var id uint64
	if value := c.Query("taskId"); value != "" {
		var err error
		id, err = strconv.ParseUint(value, 10, 64)
		if err != nil || id == 0 {
			respErr(c, errBadRequest("任务 ID 无效"))
			return
		}
	}
	out, err := a.Cron.TaskLogs(c.Request.Context(), uint(id), page, size)
	if err != nil {
		respErr(c, err)
		return
	}
	respOK(c, out)
}
