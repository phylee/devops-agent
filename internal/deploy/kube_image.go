package deploy

import (
	"errors"
	"regexp"
	"strings"
)

var (
	sha1Commit    = regexp.MustCompile(`^[a-f0-9]{40}$`)
	imageDigestRE = regexp.MustCompile(`sha256:[a-f0-9]{64}`)
	imageTargetRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]*@sha256:[a-f0-9]{64}$`)
	LabelNameRE   = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
	SubdomainName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`)
)

func ImageDigest(image string) string {
	return imageDigestRE.FindString(image)
}

func SameImage(a, b string) bool {
	da, db := ImageDigest(a), ImageDigest(b)
	if da != "" && db != "" {
		return da == db
	}
	return strings.TrimSpace(a) != "" && strings.TrimSpace(a) == strings.TrimSpace(b)
}

func ValidateTargetImage(image string) error {
	if !imageTargetRE.MatchString(image) {
		return errors.New("目标镜像必须是完整引用并带不可变摘要，例如 registry.example.com/app@sha256:…")
	}
	if strings.Contains(image, "//") || strings.Contains(image, "..") {
		return errors.New("目标镜像引用无效")
	}
	return nil
}
