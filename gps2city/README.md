# gps2city

面向多个图库的 Go 包。共用一份地名 SQLite，输入 WGS84 纬度、经度，反查附近的城市或自定义地点。也可按名称或别名查坐标。图库无需向第三方发送照片、GPS 或账号信息。

## 从其他 Go 项目调用

```go
package main

import (
    "context"
    "fmt"
    "log"

    "github.com/longbai/cloudphotos/gps2city"
)

func main() {
    path, err := gps2city.DefaultPath()
    if err != nil { log.Fatal(err) }
    // 第三个参数可换成本地 GeoNames ZIP 或 CSV 的路径。
    if _, err = gps2city.Initialize(context.Background(), path, ""); err != nil {
        log.Fatal(err)
    }
    book, err := gps2city.Open(path)
    if err != nil { log.Fatal(err) }
    defer book.Close()
    p, err := book.Reverse(13.75398, 100.50144)
    if err != nil { log.Fatal(err) }
    if p != nil {
        zh, en := p.Countries()
        fmt.Println(zh, p.ZH, en, p.EN)
    }
    matches, err := book.Lookup("吉隆坡")
    if err != nil { log.Fatal(err) }
    for _, m := range matches { fmt.Println(m.Country, m.Lat, m.Lon) }
}
```

- `DefaultPath` 读取 `GPS2CITY_DB`，默认使用 `os.UserConfigDir()/gps2city/addresses.sqlite`。可向 API 显式传入其他路径。
- `Initialize` 优先复用已有库。新建时优先导入指定文件，否则先找库旁的 `cities15000.zip`，缺失时从 GeoNames 下载并缓存。指定文件有误时返回错误。
- `ImportFile` 增量导入 GeoNames ZIP 或 CSV。`ImportCSV` 支持任意 io.Reader。导入按国家代码、中英文名称和坐标去重，重复记录更新半径与别名。无效记录导致整次回滚。仅使用专用数据库。
- 每次扫描打开一个 `Book`，复用只读快照，结束后关闭。更新前先关闭读者，更新后重新打开。调用方可保存 `Book.Revision`，版本变化时刷新私有缓存。共享库只保存地名点、别名和空间索引。
- `Reverse` 使用三维 R-tree 和球面距离，未命中返回 `nil, nil`。`Lookup` 忽略大小写和多余空白，返回全部同名点。`DistanceKM` 返回球面距离。`Address` 可独立返回中国行政区中文路径。
- GeoNames 城市默认匹配半径 25 公里，返回范围内最近的居民点。国界、市界、山区和海岛附近可能偏差较大。此功能不提供街道、门牌定位。简版包缺少语言标签，ZH 取首个纯汉字别名，可能缺失或为其他语言的汉字写法。EN 采用 ASCII 名，可能为当地拼写或转写。需要精确双语名时可导入自定义数据。

## CSV

UTF-8，坐标按纬度、经度排列。至少提供一种名称。国家代码、别名和半径可省略，半径默认 500 米，最大 100000 米。用竖线分隔别名。

```csv
country,name_zh,name_en,latitude,longitude,aliases,radius_m
TH,曼谷,Bangkok,13.75398,100.50144,Krung Thep,25000
MY,吉隆坡,Kuala Lumpur,3.1412,101.68653,KL,25000
```

## 数据来源

- [GeoNames](https://www.geonames.org/) 提供 [全球城市包和单国 ZIP](https://download.geonames.org/export/dump/)，按 [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/) 授权。导入器筛选居民点、整理别名并建立空间索引。可导入 TH.zip 或 MY.zip 增加小城镇。
- 中国行政区边界由 [AreaCity](https://github.com/xiangyuecn/AreaCity-JsSpider-StatsGov/releases/tag/2025.251231.260403) 的 ok_geo.csv 简化生成，见 [原始 MIT 许可](LICENSE-AreaCity)。运行 `python3 generate.py /path/to/ok_geo.csv` 重建 districts.gz。仅在边界判断时将坐标近似转换为 GCJ-02。
