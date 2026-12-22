//go:build !darwin

package main

func registerNativeApple(map[string]commandFactory) {}

func providerOrder() []string {
	return []string{"apple", "baidu", "huawei", "oppo", "xiaomi"}
}
