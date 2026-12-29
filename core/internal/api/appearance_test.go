package api

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/ypanel/core/internal/db"
	"github.com/ypanel/core/internal/middleware"
	"github.com/ypanel/core/internal/model"
	"github.com/ypanel/core/internal/rbac"
	"github.com/ypanel/core/internal/service"
	"github.com/ypanel/shared/dto"
	"github.com/ypanel/shared/errs"
)

func TestAccountAppearanceAndBackgroundOwnership(t *testing.T) {
	database, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	conn, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	auth, err := service.NewAuth(database, service.NewSettingService(database))
	if err != nil {
		t.Fatal(err)
	}
	roles := rbac.New(database)
	member := func(name string) (uint, string) {
		t.Helper()
		user := model.User{Username: name, Password: "fixture", Role: "viewer", Status: 1, TokenVersion: 1}
		if err := database.Create(&user).Error; err != nil {
			t.Fatal(err)
		}
		token, _, err := auth.IssueToken(&user)
		if err != nil {
			t.Fatal(err)
		}
		return user.ID, token
	}
	uid, token := member("appearance-owner")
	_, other := member("appearance-other")
	handlers := &AuthAPI{Auth: auth}
	engine := gin.New()
	const endpoint = "/auth/appearance"
	engine.GET(endpoint, middleware.Auth(auth, roles), handlers.Appearance)
	engine.PUT(endpoint, middleware.Auth(auth, roles), handlers.SaveAppearance)
	engine.GET(endpoint+"/image/:version", middleware.Auth(auth, roles), handlers.AppearanceImage)

	request := func(method, path, bearer string, data *dto.AppearanceSaveReq, attachment []byte) *httptest.ResponseRecorder {
		t.Helper()
		var body bytes.Buffer
		var contentType string
		if data != nil {
			form := multipart.NewWriter(&body)
			encoded, err := json.Marshal(data)
			if err != nil {
				t.Fatal(err)
			}
			if err := form.WriteField("appearance", string(encoded)); err != nil {
				t.Fatal(err)
			}
			if attachment != nil {
				part, err := form.CreateFormFile("image", "fixture.bin")
				if err != nil {
					t.Fatal(err)
				}
				if _, err := part.Write(attachment); err != nil {
					t.Fatal(err)
				}
			}
			if err := form.Close(); err != nil {
				t.Fatal(err)
			}
			contentType = form.FormDataContentType()
		}
		req := httptest.NewRequest(method, path, &body)
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, req)
		return response
	}
	profile := func(response *httptest.ResponseRecorder, code int) dto.AppearanceProfile {
		t.Helper()
		var envelope struct {
			Code int
			Data dto.AppearanceProfile
		}
		if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil || envelope.Code != code {
			t.Fatalf("expected code %d, got %s", code, response.Body)
		}
		return envelope.Data
	}

	profile(request(http.MethodGet, endpoint, "", nil, nil), errs.CodeUnauthorized)
	initial := profile(request(http.MethodGet, endpoint, token, nil, nil), 0)
	if initial.Revision != 0 || initial.Settings.Tabbar || initial.Settings.Opacity.Panel != 100 {
		t.Fatalf("unexpected first-use defaults: %+v", initial)
	}

	var pngImage bytes.Buffer
	if err := png.Encode(&pngImage, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	change := initial.AppearanceSaveReq
	change.Settings.Background = dto.AppearanceBackground{Kind: "upload", Fit: "cover"}
	change.Settings.Tabbar, change.Settings.CSSEnabled = true, true
	change.Settings.CustomCSS = ".yd-table-toolbar { border-radius: 8px; }"
	profile(request(http.MethodPut, endpoint, token, &change, []byte("<svg />")), errs.CodeBadRequest)
	first := profile(request(http.MethodPut, endpoint, token, &change, pngImage.Bytes()), 0)
	if first.Revision != 1 || first.ImageVersion == "" || !first.Settings.Tabbar || first.Settings.CustomCSS != change.Settings.CustomCSS {
		t.Fatalf("unexpected saved profile: %+v", first)
	}
	imagePath := endpoint + "/image/" + first.ImageVersion
	response := request(http.MethodGet, imagePath, token, nil, nil)
	if !bytes.Equal(response.Body.Bytes(), pngImage.Bytes()) || response.Header().Get("Content-Type") != "image/png" || response.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal("authenticated image data or headers do not match")
	}
	profile(request(http.MethodGet, imagePath, other, nil, nil), errs.CodeNotFound)
	if found := profile(request(http.MethodGet, endpoint, other, nil, nil), 0); found.Revision != 0 || found.ImageVersion != "" || found.Settings.CustomCSS != "" {
		t.Fatal("another account received the owner's appearance")
	}
	profile(request(http.MethodPut, endpoint, token, &change, pngImage.Bytes()), errs.CodeConflict)

	next := first.AppearanceSaveReq
	next.Settings.Tabbar = false
	saved := profile(request(http.MethodPut, endpoint, token, &next, nil), 0)
	if saved.Revision != 2 || saved.Settings.Tabbar || saved.ImageVersion != first.ImageVersion {
		t.Fatalf("updating tabs must keep the uploaded image: %+v", saved)
	}
	profile(request(http.MethodPut, endpoint, token, &next, nil), errs.CodeConflict)

	next = saved.AppearanceSaveReq
	next.Settings.Background = dto.AppearanceBackground{Kind: "url", Value: "file:///tmp/wallpaper.png", Fit: "cover"}
	profile(request(http.MethodPut, endpoint, token, &next, nil), errs.CodeBadRequest)
	next.Settings.Background = dto.AppearanceBackground{Kind: "color", Color: "#113355"}
	last := profile(request(http.MethodPut, endpoint, token, &next, nil), 0)
	if last.Revision != 3 || last.ImageVersion != "" {
		t.Fatalf("switching to a solid color must remove the uploaded image: %+v", last)
	}
	profile(request(http.MethodGet, imagePath, token, nil, nil), errs.CodeNotFound)

	if err := database.Delete(&model.User{}, uid).Error; err != nil {
		t.Fatal(err)
	}
	var remaining int64
	if err := database.Model(&model.UserAppearance{}).Where("user_id = ?", uid).Count(&remaining).Error; err != nil || remaining != 0 {
		t.Fatalf("deleted account retained appearance data: count=%d, error=%v", remaining, err)
	}
	profile(request(http.MethodGet, endpoint, token, nil, nil), errs.CodeUnauthorized)
}
