import { Navigate, useNavigate } from 'react-router';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Spinner } from '@heroui/react';
import { AuthPage } from '@/components/AuthPage';
import { api } from '@/lib/api/client';
import { getDesktopBridge } from '@/lib/desktop/bridge';
import type { User } from '@/lib/api/types';

export function AuthRoutes() {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const isLocalWorkspace = Boolean(getDesktopBridge()?.isLocalWorkspace);

  const providersQuery = useQuery({
    queryKey: ['auth', 'providers'],
    queryFn: api.authProviders,
    staleTime: 60_000,
    retry: false,
    enabled: !isLocalWorkspace,
  });

  if (isLocalWorkspace || providersQuery.data?.deployment_mode === 'local') {
    return <Navigate to="/mail" replace />;
  }

  if (providersQuery.isLoading) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-background">
        <Spinner size="lg" />
      </div>
    );
  }

  const handleSuccess = (user: User) => {
    qc.setQueryData(['auth', 'me'], { user });
    navigate('/mail', { replace: true });
  };

  return <AuthPage onSuccess={handleSuccess} />;
}

export default AuthRoutes;
