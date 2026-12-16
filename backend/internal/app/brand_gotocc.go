package app

import (
	"regexp"
	"strings"
)

var legacyBrand = regexp.MustCompile("(?i)影策|影测|\\byingce(?: studio)?\\b")

func siteBrandCopy(text, brand string) string {
	return legacyBrand.ReplaceAllStringFunc(text, func(string) string { return brand })
}

// 只处理展示字段，保留安装包、协议标识、历史版本和校验信息。
func pluginDisplayCopy(text string) string {
	text = strings.ReplaceAll(text, ".yingce-plugin", ".zip")
	text = strings.ReplaceAll(text, "yingce.plugin/v1", "gotocanvas.plugin/v1")
	return siteBrandCopy(text, "平台")
}
