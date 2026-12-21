# cloudphotos
A Go CLI inspired by osxphotos for searching, organizing, exporting, and incrementally backing up photos, videos, and metadata from Cloud Gallery.

## 项目目录

- [apple](apple/) 提供 Apple Photos 图库查询、导出、导入和编辑命令行工具。
- [huawei](huawei/) 提供华为云图库命令行工具和 [Codex 技能](huawei/skills/huaweiphotos/)。
- [gps2city](gps2city/) 提供离线地名查询和 GPS 反查。其他 Go 项目可导入 `github.com/longbai/cloudphotos/gps2city`。

## 构建和测试

各子目录共用根目录的 Go 模块。在仓库根目录执行以下命令。

```sh
go test ./...
CGO_ENABLED=0 go build -o ./apple/applephotos ./apple/cmd/applephotos
./apple/applephotos --help
go build -o ./huawei/huawei ./huawei/cmd/huawei
./huawei/huawei --help
```

厂商数据按 `~/.cloudphotos/<厂商>/` 隔离。华为使用 [huawei/](huawei/README.md)，百度预留 `~/.cloudphotos/baidu/`。
