package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"

	"github.com/ypanel/core/internal/model"
	"github.com/ypanel/shared/dto"
	"github.com/ypanel/shared/errs"
)

const AppearanceImageLimit = 8 << 20

var appearanceColor = regexp.MustCompile("^#[0-9a-fA-F]{6}$")

func defaultAppearance() dto.AppearanceSettings {
	return dto.AppearanceSettings{
		Theme: "default", Background: dto.AppearanceBackground{Kind: "default"},
		Opacity: dto.AppearanceOpacity{Bar: 100, Sidebar: 100, Panel: 100, Window: 100},
	}
}

func (a *Auth) Appearance(ctx context.Context, uid uint) (dto.AppearanceProfile, error) {
	if uid == 0 {
		return dto.AppearanceProfile{}, errs.ErrUnauthorized
	}
	var row model.UserAppearance
	err := a.db.WithContext(ctx).Select("revision", "settings", "image_version").Where("user_id = ?", uid).Find(&row).Error
	if err != nil {
		return dto.AppearanceProfile{}, err
	}
	settings := defaultAppearance()
	if row.Revision != 0 {
		if err := json.Unmarshal([]byte(row.Settings), &settings); err != nil {
			return dto.AppearanceProfile{}, err
		}
	}
	return dto.AppearanceProfile{
		AppearanceSaveReq: dto.AppearanceSaveReq{Settings: settings, Revision: row.Revision}, ImageVersion: row.ImageVersion,
	}, nil
}

func (a *Auth) SaveAppearance(ctx context.Context, uid uint, req dto.AppearanceSaveReq, image []byte) (dto.AppearanceProfile, error) {
	if uid == 0 {
		return dto.AppearanceProfile{}, errs.ErrUnauthorized
	}
	if uint64(req.Revision) >= (1<<53)-1 {
		return dto.AppearanceProfile{}, appearanceInvalid("外观版本无效")
	}
	if err := normalizeAppearance(&req.Settings); err != nil {
		return dto.AppearanceProfile{}, err
	}
	if len(image) > 0 && req.Settings.Background.Kind != "upload" {
		return dto.AppearanceProfile{}, appearanceInvalid("请先选择上传图片作为背景")
	}
	encoded, err := json.Marshal(req.Settings)
	if err != nil {
		return dto.AppearanceProfile{}, err
	}
	conflict := errs.New(errs.CodeConflict, "error.appearanceConflict", "外观已在其他页面更新，请重新载入")
	// A failed write must not put the personal stylesheet or image into the SQL log.
	db := a.db.Session(&gorm.Session{Logger: logger.Discard}).WithContext(ctx)
	row := model.UserAppearance{UserID: uid, Revision: req.Revision + 1, Settings: string(encoded)}
	keepImage := req.Settings.Background.Kind == "upload" && len(image) == 0
	if keepImage {
		res := db.Select("image_version").Where("user_id = ? AND revision = ?", uid, req.Revision).Find(&row)
		if res.Error != nil {
			return dto.AppearanceProfile{}, res.Error
		}
		if res.RowsAffected == 0 && req.Revision != 0 {
			return dto.AppearanceProfile{}, conflict
		}
		if row.ImageVersion == "" {
			return dto.AppearanceProfile{}, appearanceInvalid("请选择要上传的背景图片")
		}
	}
	if len(image) > 0 {
		row.ImageMIME, err = validateAppearanceImage(image)
		if err != nil {
			return dto.AppearanceProfile{}, err
		}
		digest := sha256.Sum256(image)
		row.Image, row.ImageVersion = image, hex.EncodeToString(digest[:])
	}
	var result *gorm.DB
	if req.Revision == 0 {
		result = db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "user_id"}}, DoNothing: true}).Create(&row)
	} else {
		values := map[string]any{"settings": row.Settings, "revision": row.Revision}
		if !keepImage {
			values["image_version"], values["image_mime"], values["image"] = row.ImageVersion, row.ImageMIME, row.Image
		}
		result = db.Model(&model.UserAppearance{}).Where("user_id = ? AND revision = ?", uid, req.Revision).Updates(values)
	}
	if result.Error != nil {
		return dto.AppearanceProfile{}, result.Error
	}
	if result.RowsAffected == 0 {
		return dto.AppearanceProfile{}, conflict
	}
	req.Revision = row.Revision
	return dto.AppearanceProfile{AppearanceSaveReq: req, ImageVersion: row.ImageVersion}, nil
}

func (a *Auth) AppearanceImage(ctx context.Context, uid uint, version string) (string, []byte, error) {
	if uid == 0 {
		return "", nil, errs.ErrUnauthorized
	}
	if len(version) != 2*sha256.Size {
		return "", nil, errs.ErrNotFound
	}
	var row model.UserAppearance
	err := a.db.WithContext(ctx).Select("image_mime", "image").Where("user_id = ? AND image_version = ?", uid, version).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = errs.ErrNotFound
	}
	return row.ImageMIME, row.Image, err
}

func validateAppearanceImage(image []byte) (string, error) {
	if len(image) > AppearanceImageLimit {
		return "", appearanceInvalid("背景图片最大为 8 MiB")
	}
	mime := http.DetectContentType(image)
	if mime != "image/png" && mime != "image/jpeg" && mime != "image/webp" {
		return "", appearanceInvalid("背景图片须为 PNG、JPEG 或 WebP")
	}
	w, h, err := imageDimensions(image, mime)
	if err != nil || w < 1 || h < 1 || w > 8192 || h > 8192 || int64(w)*int64(h) > 24_000_000 {
		return "", appearanceInvalid("背景图片须可解码且不超过 2400 万像素，单边最多 8192 像素")
	}
	return mime, nil
}

func normalizeAppearance(v *dto.AppearanceSettings) error {
	switch v.Theme {
	case "default", "light", "dark", "system":
	default:
		return appearanceInvalid("请选择有效的颜色模式")
	}
	if v.Accent != "" && !appearanceColor.MatchString(v.Accent) {
		return appearanceInvalid("主题色须为六位十六进制颜色")
	}
	v.Accent = strings.ToLower(v.Accent)
	for _, opacity := range [...]int{v.Opacity.Bar, v.Opacity.Sidebar, v.Opacity.Panel, v.Opacity.Window} {
		if opacity < 0 || opacity > 100 {
			return appearanceInvalid("不透明度须在 0 到 100 之间")
		}
	}
	if len(v.CustomCSS) > 32<<10 || !utf8.ValidString(v.CustomCSS) || strings.ContainsRune(v.CustomCSS, 0) {
		return appearanceInvalid("自定义 CSS 须为 32 KiB 以内的文本")
	}

	b := v.Background
	clean := dto.AppearanceBackground{Kind: b.Kind}
	switch b.Kind {
	case "default":
	case "color", "gradient":
		if !appearanceColor.MatchString(b.Color) {
			return appearanceInvalid("背景须为六位十六进制颜色")
		}
		clean.Color = strings.ToLower(b.Color)
		if b.Kind == "gradient" {
			if !appearanceColor.MatchString(b.EndColor) || b.Angle < 0 || b.Angle > 360 {
				return appearanceInvalid("请填写有效的渐变终点色与角度")
			}
			clean.EndColor, clean.Angle = strings.ToLower(b.EndColor), b.Angle
		}
	case "preset", "url", "upload":
		if b.Fit != "cover" && b.Fit != "contain" {
			return appearanceInvalid("请选择有效的图片填充方式")
		}
		clean.Fit = b.Fit
		if b.Kind == "preset" {
			switch b.Value {
			case "milkyway-peaks", "cloud-peaks", "purple-ridge", "dark-dunes", "night-sky":
				clean.Value = b.Value
			default:
				return appearanceInvalid("请选择有效的内置背景")
			}
		}
		if b.Kind == "url" {
			value := strings.TrimSpace(b.Value)
			u, err := url.Parse(value)
			if len(value) > 2048 || err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil || strings.Contains(value, "\\") {
				return appearanceInvalid("请输入不含账号密码的 HTTP 或 HTTPS 图片链接")
			}
			clean.Value = u.String()
		}
	default:
		return appearanceInvalid("请选择有效的背景类型")
	}
	v.Background = clean
	return nil
}

func appearanceInvalid(message string) error {
	return errs.New(errs.CodeBadRequest, "error.appearanceInvalid", message)
}
