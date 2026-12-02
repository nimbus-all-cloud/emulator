package gcp

import (
	"context"
	"database/sql"
	"strconv"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"

	pubsubv1 "google.golang.org/genproto/googleapis/pubsub/v1"
)

// RegisterGRPC wires the Pub/Sub Publisher and Subscriber gRPC services
// (gateway.GRPCService, SPEC §3.5/§7). The genproto
// google.golang.org/genproto/googleapis/pubsub/v1 package aliases the
// cloud.google.com/go/pubsub apiv1 pubsubpb types; see INTEGRATION.md.
func (s *pubsubService) RegisterGRPC(gs *grpc.Server) {
	pubsubv1.RegisterPublisherServer(gs, &publisherGRPC{svc: s})
	pubsubv1.RegisterSubscriberServer(gs, &subscriberGRPC{svc: s})
}

func grpcErr(err error, notFoundMsg string) error {
	if err == sql.ErrNoRows {
		return status.Error(codes.NotFound, notFoundMsg)
	}
	return status.Errorf(codes.Internal, "%v", err)
}

// --- Publisher ---

type publisherGRPC struct {
	pubsubv1.UnimplementedPublisherServer
	svc *pubsubService
}

func (p *publisherGRPC) CreateTopic(ctx context.Context, t *pubsubv1.Topic) (*pubsubv1.Topic, error) {
	if t.GetName() == "" {
		return nil, status.Error(codes.InvalidArgument, "topic name is required")
	}
	created, _, err := p.svc.createTopic(ctx, t.GetName(), t.GetLabels())
	if err != nil {
		return nil, status.Errorf(codes.Internal, "%v", err)
	}
	if !created {
		return nil, status.Errorf(codes.AlreadyExists, "topic %s already exists", t.GetName())
	}
	return &pubsubv1.Topic{Name: t.GetName(), Labels: t.GetLabels()}, nil
}

func (p *publisherGRPC) GetTopic(ctx context.Context, req *pubsubv1.GetTopicRequest) (*pubsubv1.Topic, error) {
	attrs, err := p.svc.getTopic(ctx, req.GetTopic())
	if err != nil {
		return nil, status.Errorf(codes.Internal, "%v", err)
	}
	if attrs == nil {
		return nil, status.Errorf(codes.NotFound, "topic %s not found", req.GetTopic())
	}
	return &pubsubv1.Topic{Name: req.GetTopic(), Labels: strLabels(attrs)}, nil
}

func (p *publisherGRPC) ListTopics(ctx context.Context, req *pubsubv1.ListTopicsRequest) (*pubsubv1.ListTopicsResponse, error) {
	topics, err := p.svc.listTopics(ctx, projectSegment(req.GetProject()))
	if err != nil {
		return nil, status.Errorf(codes.Internal, "%v", err)
	}
	resp := &pubsubv1.ListTopicsResponse{}
	for _, t := range topics {
		resp.Topics = append(resp.Topics, &pubsubv1.Topic{
			Name:   str(t, "name"),
			Labels: strLabels(t),
		})
	}
	return resp, nil
}

func (p *publisherGRPC) ListTopicSubscriptions(ctx context.Context, req *pubsubv1.ListTopicSubscriptionsRequest) (*pubsubv1.ListTopicSubscriptionsResponse, error) {
	subs, err := p.svc.listPrimary(ctx, "gcp_pubsub_subscriptions", `topic = ?`, req.GetTopic())
	if err != nil {
		return nil, status.Errorf(codes.Internal, "%v", err)
	}
	resp := &pubsubv1.ListTopicSubscriptionsResponse{}
	for _, sub := range subs {
		resp.Subscriptions = append(resp.Subscriptions, sub.Name)
	}
	return resp, nil
}

func (p *publisherGRPC) DeleteTopic(ctx context.Context, req *pubsubv1.DeleteTopicRequest) (*emptypb.Empty, error) {
	if err := p.svc.deleteTopic(ctx, req.GetTopic()); err != nil {
		return nil, grpcErr(err, "topic "+req.GetTopic()+" not found")
	}
	return &emptypb.Empty{}, nil
}

func (p *publisherGRPC) Publish(ctx context.Context, req *pubsubv1.PublishRequest) (*pubsubv1.PublishResponse, error) {
	msgs := make([]pubsubMessage, 0, len(req.GetMessages()))
	for _, m := range req.GetMessages() {
		pm := pubsubMessage{Data: m.GetData(), Attributes: m.GetAttributes()}
		if m.GetPublishTime() != nil {
			pm.PublishTime = m.GetPublishTime().AsTime().UTC().Format(time.RFC3339Nano)
		}
		msgs = append(msgs, pm)
	}
	ids, err := p.svc.publish(ctx, req.GetTopic(), msgs)
	if err != nil {
		return nil, grpcErr(err, "topic "+req.GetTopic()+" not found")
	}
	return &pubsubv1.PublishResponse{MessageIds: ids}, nil
}

// strLabels extracts a labels map from decoded attributes JSON.
func strLabels(attrs map[string]any) map[string]string {
	out := map[string]string{}
	for k, v := range obj(attrs, "labels") {
		if sv, ok := v.(string); ok {
			out[k] = sv
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// projectSegment normalizes a gRPC "projects/{p}" parent (or bare id) to a
// project id.
func projectSegment(parent string) string {
	if len(parent) > 9 && parent[:9] == "projects/" {
		return parent[9:]
	}
	return parent
}

// --- Subscriber ---

type subscriberGRPC struct {
	pubsubv1.UnimplementedSubscriberServer
	svc *pubsubService
}

func projectOf(name string) string {
	p, _ := splitResourceName(name)
	return p
}

func (s *subscriberGRPC) CreateSubscription(ctx context.Context, sub *pubsubv1.Subscription) (*pubsubv1.Subscription, error) {
	name := sub.GetName()
	if name == "" {
		if sub.GetTopic() == "" {
			return nil, status.Error(codes.InvalidArgument, "subscription name or topic is required")
		}
		name = subName(projectOf(sub.GetTopic()), "sub-"+shortID()[:8])
	}
	attrs, created, err := s.svc.createSubscription(ctx, name, sub.GetTopic(),
		int(sub.GetAckDeadlineSeconds()), sub.GetLabels())
	if err != nil {
		return nil, status.Errorf(codes.Internal, "%v", err)
	}
	if !created {
		return nil, status.Errorf(codes.AlreadyExists, "subscription %s already exists", name)
	}
	return &pubsubv1.Subscription{
		Name:               name,
		Topic:              str(attrs, "topic"),
		AckDeadlineSeconds: int32(s.svc.subscriptionAckDeadline(ctx, name)),
		Labels:             sub.GetLabels(),
	}, nil
}

func (s *subscriberGRPC) GetSubscription(ctx context.Context, req *pubsubv1.GetSubscriptionRequest) (*pubsubv1.Subscription, error) {
	attrs, err := s.svc.getSubscription(ctx, req.GetSubscription())
	if err != nil {
		return nil, status.Errorf(codes.Internal, "%v", err)
	}
	if attrs == nil {
		return nil, status.Errorf(codes.NotFound, "subscription %s not found", req.GetSubscription())
	}
	return &pubsubv1.Subscription{
		Name:               req.GetSubscription(),
		Topic:              str(attrs, "topic"),
		AckDeadlineSeconds: int32(s.svc.subscriptionAckDeadline(ctx, req.GetSubscription())),
		Labels:             strLabels(attrs),
	}, nil
}

func (s *subscriberGRPC) ListSubscriptions(ctx context.Context, req *pubsubv1.ListSubscriptionsRequest) (*pubsubv1.ListSubscriptionsResponse, error) {
	subs, err := s.svc.listSubscriptions(ctx, projectSegment(req.GetProject()))
	if err != nil {
		return nil, status.Errorf(codes.Internal, "%v", err)
	}
	resp := &pubsubv1.ListSubscriptionsResponse{}
	for _, sub := range subs {
		resp.Subscriptions = append(resp.Subscriptions, &pubsubv1.Subscription{
			Name:               str(sub, "name"),
			Topic:              str(sub, "topic"),
			AckDeadlineSeconds: int32(s.svc.subscriptionAckDeadline(ctx, str(sub, "name"))),
			Labels:             strLabels(sub),
		})
	}
	return resp, nil
}

func (s *subscriberGRPC) DeleteSubscription(ctx context.Context, req *pubsubv1.DeleteSubscriptionRequest) (*emptypb.Empty, error) {
	if err := s.svc.deleteSubscription(ctx, req.GetSubscription()); err != nil {
		return nil, grpcErr(err, "subscription "+req.GetSubscription()+" not found")
	}
	return &emptypb.Empty{}, nil
}

func (s *subscriberGRPC) Pull(ctx context.Context, req *pubsubv1.PullRequest) (*pubsubv1.PullResponse, error) {
	msgs, ackIDs, err := s.svc.pull(ctx, req.GetSubscription(), int(req.GetMaxMessages()))
	if err != nil {
		return nil, grpcErr(err, "subscription "+req.GetSubscription()+" not found")
	}
	resp := &pubsubv1.PullResponse{}
	for i, m := range msgs {
		ts, _ := time.Parse(time.RFC3339Nano, m.PublishTime)
		resp.ReceivedMessages = append(resp.ReceivedMessages, &pubsubv1.ReceivedMessage{
			AckId: ackIDs[i],
			Message: &pubsubv1.PubsubMessage{
				Data:        m.Data,
				Attributes:  m.Attributes,
				MessageId:   strconv.FormatInt(m.ID, 10),
				PublishTime: timestamppb.New(ts),
			},
		})
	}
	return resp, nil
}

func (s *subscriberGRPC) Acknowledge(ctx context.Context, req *pubsubv1.AcknowledgeRequest) (*emptypb.Empty, error) {
	if err := s.svc.acknowledge(ctx, req.GetSubscription(), req.GetAckIds()); err != nil {
		return nil, status.Errorf(codes.Internal, "%v", err)
	}
	return &emptypb.Empty{}, nil
}

func (s *subscriberGRPC) ModifyAckDeadline(ctx context.Context, req *pubsubv1.ModifyAckDeadlineRequest) (*emptypb.Empty, error) {
	secs := req.GetAckDeadlineSeconds()
	if secs <= 0 {
		secs = 10
	}
	deadline := s.svc.store().Now(ctx).Add(time.Duration(secs) * time.Second).Format(time.RFC3339Nano)
	for _, a := range req.GetAckIds() {
		if id, err := strconv.ParseInt(a, 10, 64); err == nil {
			_, _ = s.svc.store().DB().Exec(s.svc.store().Rebind(
				`UPDATE gcp_pubsub_messages SET deadline = ? WHERE workspace = ? AND id = ? AND subscription = ?`),
				deadline, workspacectx.From(ctx), id, req.GetSubscription())
		}
	}
	return &emptypb.Empty{}, nil
}
