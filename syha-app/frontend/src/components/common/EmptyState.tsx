import React from 'react';

interface EmptyStateProps {
  icon?: string;
  title: string;
  description?: string;
  action?: {
    label: string;
    onClick: () => void;
  };
}

export const EmptyState: React.FC<EmptyStateProps> = ({
  icon = '📭',
  title,
  description,
  action,
}) => {
  return (
    <div style={{
      display: 'flex',
      flexDirection: 'column',
      alignItems: 'center',
      justifyContent: 'center',
      padding: '48px 24px',
      textAlign: 'center',
    }}>
      <div style={{ fontSize: '40px', marginBottom: '12px', opacity: 0.7 }}>{icon}</div>
      <h3 style={{
        fontSize: '16px',
        fontWeight: 600,
        color: 'var(--color-text-primary, #0F172A)',
        marginBottom: '8px',
      }}>
        {title}
      </h3>
      {description && (
        <p style={{
          fontSize: '13px',
          color: 'var(--color-text-secondary, #475569)',
          marginBottom: '16px',
          maxWidth: '280px',
          lineHeight: 1.5,
        }}>
          {description}
        </p>
      )}
      {action && (
        <button
          onClick={action.onClick}
          style={{
            padding: '8px 20px',
            background: 'var(--color-primary, #2563A8)',
            color: '#FFFFFF',
            border: 'none',
            borderRadius: '8px',
            fontSize: '14px',
            fontWeight: 500,
            cursor: 'pointer',
          }}
        >
          {action.label}
        </button>
      )}
    </div>
  );
};
