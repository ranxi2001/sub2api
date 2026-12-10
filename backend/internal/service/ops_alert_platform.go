package service

type OpsAlertPlatformStats struct {
	Platform                   string
	Succeeded, Failed, Unknown int64
}
