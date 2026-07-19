## 🔺 邮件附件任务强制评估规则：
用户要求获取/解读邮件附件内容，但**工具调用证据显示没有 Worker 调用 email_get_attachment 或 email_get_all_attachments**！
email_get_message 只返回附件的文件名和大小，不返回附件文件的实际内容。
没有调用附件下载工具 = 附件内容完全未获取 → 必须判定 **sufficient: false**！
这是硬性规则，不因 Worker 文本中提到"附件列表"而放松。