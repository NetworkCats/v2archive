# V2Archive

[github.com/networkcats/v2archive](https://github.com/networkcats/v2archive)

“水深火热”是 V2EX 论坛的一个版块，用于存放管理员认为“讨论过于激烈的帖子”。未登录用户无法查看该版块，账户注册需满2年才有权访问。其中的帖子无法被 Archive.org 存档，这个软件解决了这个问题。类似Nitter等alternative frontend。

**特性：**

- 按需请求，每次请求由用户手动进行。程序不会自动化抓取。
- 内置防滥用，用户必须完成 turnstile 验证码，私有部署可关闭
- 轻量的前端
- 全文搜索，使用 sov2ex 提供的API
- noindex，这不是一个抓取 v2ex 内容农场。

许可：[AGPL-3.0](https://github.com/networkcats/v2archive/blob/main/LICENSE)