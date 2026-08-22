import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query';
import { deliveriesKeys } from '../query-keys';
import { listDeliveries, getDelivery, retryDelivery } from '../api';
import type { ListDeliveriesParams } from '../types';

export function useDeliveries(params?: ListDeliveriesParams) {
  return useQuery({
    queryKey: deliveriesKeys.list(params as Record<string, unknown>),
    queryFn: () => listDeliveries(params),
    // Polling fallback: delivery status changes are pushed over the admin SSE
    // stream (notification.* events invalidate this key); poll as fallback.
    refetchInterval: 30000,
  });
}

export function useDelivery(id: string) {
  return useQuery({
    queryKey: deliveriesKeys.detail(id),
    queryFn: () => getDelivery(id),
    enabled: !!id,
  });
}

export function useRetryDelivery() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => retryDelivery(id),
    onSuccess: () => {
      // Invalidate both list and detail caches so any consumer stays fresh.
      queryClient.invalidateQueries({ queryKey: deliveriesKeys.all });
    },
  });
}
