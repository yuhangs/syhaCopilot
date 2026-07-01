import React from 'react';

interface SkeletonProps {
  width?: string | number;
  height?: string | number;
  borderRadius?: string;
  style?: React.CSSProperties;
}

const baseStyle: React.CSSProperties = {
  background: 'linear-gradient(90deg, #E2E8F0 25%, #F1F5F9 50%, #E2E8F0 75%)',
  backgroundSize: '200% 100%',
  animation: 'skeletonShimmer 1.5s ease-in-out infinite',
};

export const Skeleton: React.FC<SkeletonProps> = ({
  width = '100%',
  height = '16px',
  borderRadius = '4px',
  style,
}) => {
  return (
    <div
      style={{
        ...baseStyle,
        width,
        height,
        borderRadius,
        ...style,
      }}
    />
  );
};

/** Session list loading skeleton */
export const SessionListSkeleton: React.FC = () => {
  return (
    <div style={{ padding: '12px 8px' }}>
      {/* Group title */}
      <Skeleton width="40px" height="12px" style={{ margin: '8px 8px 4px' }} />
      {/* Session items */}
      {[...Array(5)].map((_, i) => (
        <div
          key={i}
          style={{
            display: 'flex',
            alignItems: 'center',
            gap: '8px',
            padding: '10px 12px',
            margin: '2px 4px',
            borderRadius: '8px',
          }}
        >
          <Skeleton width="18px" height="18px" borderRadius="50%" />
          <div style={{ flex: 1 }}>
            <Skeleton width={`${60 + Math.random() * 30}%`} height="14px" style={{ marginBottom: '4px' }} />
            <Skeleton width={`${30 + Math.random() * 20}%`} height="10px" />
          </div>
        </div>
      ))}
      {/* Another group */}
      <Skeleton width="30px" height="12px" style={{ margin: '12px 8px 4px' }} />
      {[...Array(3)].map((_, i) => (
        <div
          key={`g2-${i}`}
          style={{
            display: 'flex',
            alignItems: 'center',
            gap: '8px',
            padding: '10px 12px',
            margin: '2px 4px',
            borderRadius: '8px',
          }}
        >
          <Skeleton width="18px" height="18px" borderRadius="50%" />
          <div style={{ flex: 1 }}>
            <Skeleton width={`${50 + Math.random() * 40}%`} height="14px" style={{ marginBottom: '4px' }} />
            <Skeleton width={`${25 + Math.random() * 25}%`} height="10px" />
          </div>
        </div>
      ))}
    </div>
  );
};

/** Message list loading skeleton */
export const MessageListSkeleton: React.FC = () => {
  return (
    <div style={{ padding: '20px', display: 'flex', flexDirection: 'column', gap: '16px' }}>
      {/* System message */}
      <div style={{ display: 'flex', justifyContent: 'center' }}>
        <Skeleton width="200px" height="12px" borderRadius="6px" />
      </div>
      {/* User message */}
      <div style={{ display: 'flex', justifyContent: 'flex-end' }}>
        <Skeleton width="55%" height="60px" borderRadius="16px 16px 4px 16px" />
      </div>
      {/* AI response */}
      <div style={{ display: 'flex', justifyContent: 'flex-start' }}>
        <Skeleton width="80%" height="120px" borderRadius="4px 16px 16px 16px" />
      </div>
      {/* Another exchange */}
      <div style={{ display: 'flex', justifyContent: 'flex-end' }}>
        <Skeleton width="40%" height="44px" borderRadius="16px 16px 4px 16px" />
      </div>
      <div style={{ display: 'flex', justifyContent: 'flex-start' }}>
        <Skeleton width="70%" height="90px" borderRadius="4px 16px 16px 16px" />
      </div>
    </div>
  );
};

// Inject the shimmer animation into the document
if (typeof document !== 'undefined') {
  const styleId = 'skeleton-shimmer-style';
  if (!document.getElementById(styleId)) {
    const style = document.createElement('style');
    style.id = styleId;
    style.textContent = `
      @keyframes skeletonShimmer {
        0% { background-position: 200% 0; }
        100% { background-position: -200% 0; }
      }
    `;
    document.head.appendChild(style);
  }
}
