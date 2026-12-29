# DDD Example

使用Clean Architecture、DDD思想，实现基本的账号登录、注册接口

## 运行需求

- docker
- golang
- gow (go install github.com/mitranim/gow@latest)

## Make命令

- `make serve` 启动本地测试服务
- `make clean` 清除docker容器
- `make test` 执行测试
- `make test-e2e` 执行 http api e2e 测试

## 接口测试

VSCode可以使用[test/api.http](./test/api.http)测试脚本对本地启动好的服务进行测试，需要安装`REST Client`插件

## 项目结构

### [/cmd/server](./cmd/server/)

服务器二进制命令行启动代码

### [/internal/bootstrap](./internal/bootstrap/)

启动组装，负责数据库、迁移、OAuth客户端、依赖注入和http服务生命周期

### [/internal/option](./internal/option/)

系统配置

### [/internal/presentaion](./internal/presentation/)

表现层，http、grpc、定时任务、队列consumer等

#### [/internal/app](./internal/app/)

业务逻辑层

表现层所有的请求都由app/handler内封装的各种handler来处理

多个handler之间共用的逻辑被封装为相应的app/internal/service，service只应该被handler调用，不应该被直接使用

handler与service只依赖/app/adapter内定义的接口，不直接使用数据库、连接池等技术实现。需要在一个事务内完成多次仓储操作时，使用adapter.UnitOfWork：通过Do的回调拿到绑定在同一事务上的仓储集合，回调返回错误即整体回滚。

#### [/internal/domain](./internal/domain/)

领域逻辑

#### [/internal/infra](./internal/infra/)

基础设施，实现/app/adapter内约定的接口行为

### [/pkg/](./pkg/)

各种不包含具体业务逻辑的工具函数、对象、接口

代码不应该直接放到pkg package下面，应该被放到pkg内的子package内，避免pkg成为一个什么都能放的筐

## 参考文章

- [The Clean Architecture](https://blog.cleancoder.com/uncle-bob/2012/08/13/the-clean-architecture.html)
- [threedots.tech](https://threedots.tech/)
- [How I write HTTP services after eight years.](https://pace.dev/blog/2018/05/09/how-I-write-http-services-after-eight-years.html)
