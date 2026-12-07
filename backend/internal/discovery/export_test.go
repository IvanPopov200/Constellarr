package discovery

import "context"

// StaleDelivery computes a request's delivery now and returns its save, so a test can change the request in between.
func (s *Service) StaleDelivery(ctx context.Context, id string) (func() (Request, error), error) {
	request, err := s.requestByID(ctx, s.pool, id)
	if err != nil {
		return nil, err
	}
	delivery, available, err := s.currentDelivery(ctx, &request)
	return func() (Request, error) { return s.saveDelivery(ctx, request, delivery, available) }, err
}
