
🔺🔺🔺 **重要：以上只是附件文件名列表，不是附件内容！** 🔺🔺🔺
要获取附件的实际文件内容，你必须调用 email_get_attachment 或 email_get_all_attachments：
- 单个附件: email_get_attachment({"email_uid": "{{emailUID}}", "filename": "附件名"})
- 所有附件: email_get_all_attachments({"email_uid": "{{emailUID}}"})
下载后如果是 .docx/.xlsx/.pptx/.pdf 格式，必须继续调用 file_parse 解析内容！