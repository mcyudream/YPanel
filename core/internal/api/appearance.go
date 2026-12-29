package api

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/ypanel/core/internal/middleware"
	"github.com/ypanel/core/internal/service"
	"github.com/ypanel/shared/dto"
)

func (a *AuthAPI) Appearance(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	profile, err := a.Auth.Appearance(c.Request.Context(), c.GetUint(middleware.CtxUID))
	if err != nil {
		respErr(c, err)
		return
	}
	respOK(c, profile)
}

func (a *AuthAPI) SaveAppearance(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	const maxForm = service.AppearanceImageLimit + (256 << 10)
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxForm)
	if err := c.Request.ParseMultipartForm(maxForm); err != nil {
		respErr(c, errBadRequest("外观表单无效或超过大小限制"))
		return
	}
	form := c.Request.MultipartForm
	defer func() { _ = form.RemoveAll() }()
	values, files := form.Value["appearance"], form.File["image"]
	var req dto.AppearanceSaveReq
	if len(values) != 1 || len(values[0]) > 240<<10 || len(files) > 1 || json.Unmarshal([]byte(values[0]), &req) != nil {
		respErr(c, errBadRequest("外观表单无效"))
		return
	}
	var image []byte
	if len(files) == 1 {
		if files[0].Size <= 0 || files[0].Size > service.AppearanceImageLimit {
			respErr(c, errBadRequest("背景图片大小须在 8 MiB 以内"))
			return
		}
		file, err := files[0].Open()
		if err != nil {
			respErr(c, err)
			return
		}
		defer func() { _ = file.Close() }()
		image, err = io.ReadAll(io.LimitReader(file, service.AppearanceImageLimit+1))
		if err != nil {
			respErr(c, err)
			return
		}
	}
	profile, err := a.Auth.SaveAppearance(c.Request.Context(), c.GetUint(middleware.CtxUID), req, image)
	if err != nil {
		respErr(c, err)
		return
	}
	respOK(c, profile)
}

func (a *AuthAPI) AppearanceImage(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	mime, image, err := a.Auth.AppearanceImage(c.Request.Context(), c.GetUint(middleware.CtxUID), c.Param("version"))
	if err != nil {
		respErr(c, err)
		return
	}
	c.Data(http.StatusOK, mime, image)
}
