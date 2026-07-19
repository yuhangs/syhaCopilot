## 🔺 文件解析失败检测规则：
Worker 调用了 file_parse 工具，但返回结果显示"文档为空或无法提取文本内容"。
然而该 Worker **没有使用 code_exec 工具作为兜底方案**自行编写 Python 代码解析文件！
内置工具失败时，应该用 code_exec 编写 Python 脚本直接解析（openpyxl解析xlsx，python-docx解析docx等）。
file_parse 失败 + 未使用 code_exec 兜底 = 文件内容未真正获取 → 必须判定 **sufficient: false**！