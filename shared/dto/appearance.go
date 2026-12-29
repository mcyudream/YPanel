package dto

type AppearanceBackground struct {
	Kind     string `json:"kind"`
	Color    string `json:"color,omitempty"`
	EndColor string `json:"endColor,omitempty"`
	Angle    int    `json:"angle,omitempty"`
	Value    string `json:"value,omitempty"` // 内置壁纸 ID 或图片链接
	Fit      string `json:"fit,omitempty"`
}

type AppearanceOpacity struct {
	Bar     int `json:"bar"`
	Sidebar int `json:"sidebar"`
	Panel   int `json:"panel"`
	Window  int `json:"window"`
}

type AppearanceSettings struct {
	Theme      string               `json:"theme"`
	Accent     string               `json:"accent"`
	Background AppearanceBackground `json:"background"`
	Opacity    AppearanceOpacity    `json:"opacity"`
	Glass      bool                 `json:"glass"`
	Tabbar     bool                 `json:"tabbar"`
	CSSEnabled bool                 `json:"cssEnabled"`
	CustomCSS  string               `json:"customCSS"`
}

type AppearanceSaveReq struct {
	Settings AppearanceSettings `json:"settings"`
	Revision uint               `json:"revision"`
}

type AppearanceProfile struct {
	AppearanceSaveReq
	ImageVersion string `json:"imageVersion"`
}
