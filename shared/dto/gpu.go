package dto

import "time"

// GPUSnapshot 是节点 GPU 的实时快照。旧版 agent 不提供该字段；无设备时 Devices 为空数组。
type GPUSnapshot struct {
	CollectedAt time.Time   `json:"collectedAt"`
	Devices     []GPUDevice `json:"devices"`
}

// GPUDevice 未暴露的指标省略；真实零值仍传输。显存为字节，功耗为瓦，温度为摄氏度。
type GPUDevice struct {
	PCIAddress  string   `json:"pciAddress"`
	Name        string   `json:"name"`
	Driver      string   `json:"driver,omitempty"`
	Utilization *float64 `json:"utilization,omitempty"`
	MemoryTotal *uint64  `json:"memoryTotal,omitempty"`
	MemoryUsed  *uint64  `json:"memoryUsed,omitempty"`
	Temperature *float64 `json:"temperature,omitempty"`
	Power       *float64 `json:"power,omitempty"`
}
