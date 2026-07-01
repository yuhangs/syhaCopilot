// Simple markdown renderer for syha message content.
// Handles: **bold**, `code`, - lists, ``` blocks, ### headers, --- dividers

import React from 'react';

/** Normalize text: strip lone carriage returns and control chars that break rendering. */
function normalizeText(text: string): string {
  return text
    .replace(/\r\n/g, '\n')   // Windows CRLF → LF
    .replace(/\r/g, '\n')     // stray CR → LF
    .replace(/\t/g, '    ')   // tabs → 4 spaces (LLM tables often use \t)
    .replace(/\0/g, '')       // null bytes
    .replace(/[\u0000-\u0008\u000B\u000C\u000E-\u001F]/g, ''); // other control chars
}

export function renderMarkdown(text: string): React.ReactNode {
  if (!text) return null;

  const normalized = normalizeText(text);
  const lines = normalized.split('\n');
  const result: React.ReactNode[] = [];
  let inCodeBlock = false;
  let codeBuffer: string[] = [];

  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];

    // Code block toggle
    if (line.trim().startsWith('```')) {
      if (inCodeBlock) {
        result.push(
          <pre key={`cb-${i}`} style={{
            background: '#1E293B', color: '#E2E8F0', padding: '8px 12px',
            borderRadius: '6px', fontSize: '12px', fontFamily: 'monospace',
            overflowX: 'auto', marginBottom: '8px', whiteSpace: 'pre-wrap',
          }}>
            {codeBuffer.join('\n')}
          </pre>
        );
        codeBuffer = [];
        inCodeBlock = false;
      } else {
        inCodeBlock = true;
      }
      continue;
    }

    if (inCodeBlock) {
      codeBuffer.push(line);
      continue;
    }

    // Empty line
    if (line.trim() === '') {
      result.push(<div key={`sp-${i}`} style={{ height: '6px' }} />);
      continue;
    }

    // Divider
    if (line.trim() === '---') {
      result.push(<hr key={`hr-${i}`} style={{ border: 'none', borderTop: '1px solid #E2E8F0', margin: '12px 0' }} />);
      continue;
    }

    // Header
    if (line.startsWith('### ')) {
      result.push(
        <div key={`h3-${i}`} style={{ fontSize: '15px', fontWeight: 600, color: '#0F172A', marginTop: '12px', marginBottom: '4px' }}>
          {renderInline(line.slice(4))}
        </div>
      );
      continue;
    }
    if (line.startsWith('## ')) {
      result.push(
        <div key={`h2-${i}`} style={{ fontSize: '16px', fontWeight: 600, color: '#0F172A', marginTop: '14px', marginBottom: '4px' }}>
          {renderInline(line.slice(3))}
        </div>
      );
      continue;
    }

    // Unordered list
    if (line.match(/^[\s]*[-*]\s/)) {
      const indent = line.match(/^(\s*)/)?.[1].length || 0;
      const content = line.replace(/^[\s]*[-*]\s/, '');
      result.push(
        <div key={`li-${i}`} style={{ paddingLeft: `${16 + indent}px`, fontSize: '14px', lineHeight: 1.6, color: '#0F172A' }}>
          • {renderInline(content)}
        </div>
      );
      continue;
    }

    // Numbered list
    if (line.match(/^[\s]*\d+[\.\)]\s/)) {
      const content = line.replace(/^[\s]*\d+[\.\)]\s/, '');
      result.push(
        <div key={`ol-${i}`} style={{ paddingLeft: '16px', fontSize: '14px', lineHeight: 1.6, color: '#0F172A' }}>
          {renderInline(content)}
        </div>
      );
      continue;
    }

    // Regular paragraph — render inline markdown
    result.push(
      <div key={`p-${i}`} style={{ fontSize: '14px', lineHeight: 1.7, color: '#0F172A', wordBreak: 'break-word' }}>
        {renderInline(line)}
      </div>
    );
  }

  // Unclosed code block
  if (codeBuffer.length > 0) {
    result.push(
      <pre key="cb-last" style={{
        background: '#1E293B', color: '#E2E8F0', padding: '8px 12px',
        borderRadius: '6px', fontSize: '12px', fontFamily: 'monospace',
        overflowX: 'auto', marginBottom: '8px', whiteSpace: 'pre-wrap',
      }}>
        {codeBuffer.join('\n')}
      </pre>
    );
  }

  return <>{result}</>;
}

// Render inline markdown: **bold**, `code`
function renderInline(text: string): React.ReactNode {
  const parts: React.ReactNode[] = [];
  let remaining = text;
  let key = 0;

  // Handle **bold**
  while (remaining.includes('**')) {
    const idx = remaining.indexOf('**');
    if (idx > 0) {
      parts.push(<span key={key++}>{remaining.slice(0, idx)}</span>);
    }
    remaining = remaining.slice(idx + 2);
    const end = remaining.indexOf('**');
    if (end >= 0) {
      parts.push(<strong key={key++} style={{ fontWeight: 600 }}>{remaining.slice(0, end)}</strong>);
      remaining = remaining.slice(end + 2);
    } else {
      remaining = '**' + remaining;
      break;
    }
  }

  // Handle `inline code`
  let final: React.ReactNode[] = [];
  let rest = remaining;
  let k = key;
  // Push any bold parts first
  for (const p of parts) final.push(p);
  k = key + 100;

  while (rest.includes('`')) {
    const idx = rest.indexOf('`');
    if (idx > 0) {
      final.push(<span key={k++}>{rest.slice(0, idx)}</span>);
    }
    rest = rest.slice(idx + 1);
    const end = rest.indexOf('`');
    if (end >= 0) {
      final.push(
        <code key={k++} style={{
          background: '#F1F5F9', padding: '1px 5px', borderRadius: '3px',
          fontSize: '12px', fontFamily: 'monospace', color: '#1E4D8C',
        }}>
          {rest.slice(0, end)}
        </code>
      );
      rest = rest.slice(end + 2);
    } else {
      rest = '`' + rest;
      break;
    }
  }

  if (rest) final.push(<span key={k++}>{rest}</span>);

  return final.length > 0 ? <>{final}</> : text;
}
