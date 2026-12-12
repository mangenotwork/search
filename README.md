# search
开源倒排搜索服务


# 文档

- 需求（已冻结）：[REQUIREMENTS.md](REQUIREMENTS.md)
- 设计：[DESIGN.md](DESIGN.md)
- 执行任务：[TASKS.md](TASKS.md)
- 旧版开发记录：[TODO_List.md](TODO_List.md)

> v1.0 目标：单机 **100 万文档 / 500MB 原文 / 毫秒级** 的轻量级倒排搜索服务（HTTP，非库），
> 支持动态字段、**多值字段**、字段加权 BM25 + 业务分排序、命中位置、服务端高亮、**词项/拼音/首字母联想补全**；
> 倒排结构对齐 Lucene（段局部 docId、块打包 postings、skip/impacts、norms、WAND）。
> 下面「目录结构」为 v0.1.x 历史规划（tcp/grpc/manage 已移出 v1 范围）。


# 目录结构
- core 倒排，索引存储，搜索
- api 提供接口，封装的实现
- http_service 提供http接口
- http_manage 提供http 管理界面接口
- tcp_service 提供tcp接口
- grpc_service 提供grpc接口
- utils 公共方法


# 概念

term : 索引词
lexicon :  索引词组，是一个树，前最树
inverted file : 存储倒排列表的数据文件
postingList : 倒排列表

# 排序

排序规则 ： 时序，排序值，词频
综合排序 ： 时序 > 词频
自定义排序: 排序值 > 时序


# 分词
- https://github.com/go-ego/gse/blob/master/README_zh.md  (选定)
- https://github.com/huichen/sego （备选）
- https://github.com/wangbin/jiebago （备选，需要g++）
- 词性对照表： http://t.zoukankan.com/i80386-p-3403644.html

