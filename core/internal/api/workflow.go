package api

import (
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/ypanel/core/internal/service"
	"github.com/ypanel/shared/dto"
)

type WorkflowAPI struct {
	Cron *service.Cron
}

func (a *WorkflowAPI) List(c *gin.Context) {
	if draftID := c.Query("draftId"); draftID != "" {
		out, err := a.Cron.WorkflowForDraft(c.Request.Context(), draftID)
		if err != nil {
			respErr(c, err)
			return
		}
		respOK(c, out)
		return
	}
	page, size := pageParams(c)
	out, err := a.Cron.ListWorkflows(c.Request.Context(), page, size)
	if err != nil {
		respErr(c, err)
		return
	}
	respOK(c, out)
}

func (a *WorkflowAPI) Get(c *gin.Context) {
	id, err := idParam(c)
	if err != nil {
		respErr(c, err)
		return
	}
	out, err := a.Cron.GetWorkflow(c.Request.Context(), id)
	if err != nil {
		respErr(c, err)
		return
	}
	respOK(c, out)
}

func (a *WorkflowAPI) Create(c *gin.Context) {
	a.save(c, 0)
}

func (a *WorkflowAPI) Update(c *gin.Context) {
	id, err := idParam(c)
	if err != nil {
		respErr(c, err)
		return
	}
	a.save(c, id)
}

func (a *WorkflowAPI) save(c *gin.Context, id uint) {
	req, ok := bind[dto.WorkflowSaveReq](c)
	if !ok {
		return
	}
	out, err := a.Cron.SaveWorkflow(c.Request.Context(), id, *req)
	if err != nil {
		respErr(c, err)
		return
	}
	respOK(c, out)
}

func (a *WorkflowAPI) SetEnabled(c *gin.Context) {
	id, err := idParam(c)
	if err != nil {
		respErr(c, err)
		return
	}
	req, ok := bind[struct {
		Enabled *bool `json:"enabled" binding:"required"`
	}](c)
	if !ok {
		return
	}
	out, err := a.Cron.SetWorkflowEnabled(c.Request.Context(), id, *req.Enabled)
	if err != nil {
		respErr(c, err)
		return
	}
	respOK(c, out)
}

func (a *WorkflowAPI) Run(c *gin.Context) {
	id, err := idParam(c)
	if err != nil {
		respErr(c, err)
		return
	}
	row, err := a.Cron.RunWorkflow(c.Request.Context(), id)
	if err != nil {
		respErr(c, err)
		return
	}
	respOK(c, gin.H{"runId": row.ID})
}

func (a *WorkflowAPI) Runs(c *gin.Context) {
	id, err := idParam(c)
	if err != nil {
		respErr(c, err)
		return
	}
	page, size := pageParams(c)
	out, err := a.Cron.WorkflowRuns(c.Request.Context(), id, page, size)
	if err != nil {
		respErr(c, err)
		return
	}
	respOK(c, out)
}

func (a *WorkflowAPI) CancelRun(c *gin.Context) {
	id, err := idParam(c)
	if err != nil {
		respErr(c, err)
		return
	}
	runID, err := strconv.ParseUint(c.Param("runId"), 10, strconv.IntSize)
	if err != nil || runID == 0 {
		respErr(c, errBadRequest("运行记录 ID 不合法"))
		return
	}
	if err := a.Cron.CancelWorkflowRun(c.Request.Context(), id, uint(runID)); err != nil {
		respErr(c, err)
		return
	}
	respOK(c, struct{}{})
}

func (a *WorkflowAPI) Delete(c *gin.Context) {
	id, err := idParam(c)
	if err == nil {
		err = a.Cron.DeleteWorkflow(c.Request.Context(), id)
	}
	if err != nil {
		respErr(c, err)
		return
	}
	respOK(c, struct{}{})
}
