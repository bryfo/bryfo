import { useNavigate } from 'react-router';
import { useQueryClient } from '@tanstack/react-query';
import { AuthPage } from '@/components/AuthPage';
import type { User } from '@/lib/api/types';

export function AuthRoutes() {
  const navigate = useNavigate();
  const qc = useQueryClient();

  const handleSuccess = (user: User) => {
    qc.setQueryData(['auth', 'me'], { user });
    navigate('/mail', { replace: true });
  };

  return <AuthPage onSuccess={handleSuccess} />;
}

export default AuthRoutes;
