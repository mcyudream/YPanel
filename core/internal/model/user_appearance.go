package model

// UserAppearance 保存账号的外观配置与当前上传图片，由账号删除级联清理。
type UserAppearance struct {
	UserID       uint `gorm:"primaryKey;autoIncrement:false"`
	User         User `gorm:"constraint:OnDelete:CASCADE"`
	Revision     uint
	Settings     string
	ImageVersion string
	ImageMIME    string
	Image        []byte
}
