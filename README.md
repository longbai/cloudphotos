# cloudphotos
A Go CLI inspired by osxphotos for searching, organizing, exporting, and incrementally backing up photos, videos, and metadata from Cloud Gallery.

## 项目目录

- [huaweiphotos](huaweiphotos/) 提供华为云图库命令行工具和 [Codex 技能](huaweiphotos/skills/huaweiphotos/)。
- [gps2city](gps2city/) 提供离线地名查询和 GPS 反查。其他 Go 项目可导入 `github.com/longbai/cloudphotos/gps2city`。

## 构建和测试

两个子目录共用根目录的 Go 模块。在仓库根目录执行以下命令。

```sh
go test ./...
go build -o ./huaweiphotos/huaweiphotos ./huaweiphotos/cmd/huaweiphotos
./huaweiphotos/huaweiphotos --help
```

原有华为图库索引、会话和共享地名库仍使用各自的用户配置目录。
