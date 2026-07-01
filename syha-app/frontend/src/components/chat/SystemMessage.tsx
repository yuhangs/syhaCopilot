import React from 'react';

interface SystemMessageProps {
  text: string;
}

export const SystemMessage: React.FC<SystemMessageProps> = ({ text }) => {
  return <div className="message-system"><span>{text}</span></div>;
};
