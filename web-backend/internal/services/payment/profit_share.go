package payment

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/go-pay/gopay"
	alipayv3 "github.com/go-pay/gopay/alipay/v3"
	"github.com/go-pay/gopay/wechat/v3"
)

type SplitPartnerRequest struct {
	ReceiverAccount string
	ReceiverName    string
	ReceiverType    string
	IdentityType    string
	RelationType    string
	CustomRelation  string
	Memo            string
	OutRequestNo    string
	AppAuthToken    string
}

type ProfitShareRequest struct {
	GatewayTransactionID string
	MerchantOrderNo      string
	SplitDetails         []map[string]any
	AppAuthToken         string
}

type ProfitShareQueryRequest struct {
	GatewayTransactionID string
	MerchantOrderNo      string
	AppAuthToken         string
}

type ProfitShareReturnRequest struct {
	MerchantOrderNo  string
	MerchantReturnNo string
	ReceiverAccount  string
	Amount           float64
	Description      string
	AppAuthToken     string
}

type ProfitShareReturnQueryRequest struct {
	MerchantOrderNo  string
	MerchantReturnNo string
	AppAuthToken     string
}

type ProfitShareUnfreezeRequest struct {
	GatewayTransactionID string
	MerchantOrderNo      string
	Description          string
	AppAuthToken         string
}

type ProfitShareUnsplitAmountRequest struct {
	GatewayTransactionID string
	AppAuthToken         string
}

type SplitPartnerQueryRequest struct {
	CurrentPageNum  int
	CurrentPageSize int
	AppAuthToken    string
}

type SplitPartnerRateQueryRequest struct {
	OutRequestNo string
	AppAuthToken string
}

type ProfitShareExecutionResult struct {
	MerchantOrderNo string         `json:"merchant_order_no"`
	GatewayOrderID  string         `json:"gateway_order_id,omitempty"`
	Status          string         `json:"status,omitempty"`
	Raw             map[string]any `json:"raw"`
}

func (s *Service) RegisterSplitPartner(ctx context.Context, config *models.PaymentConfig, req SplitPartnerRequest) (map[string]any, error) {
	switch config.GatewayType {
	case "wechat":
		client, err := s.GetWechatClient(config)
		if err != nil {
			return nil, err
		}
		wc, err := s.parseWechatConfig(config)
		if err != nil {
			return nil, err
		}

		bm := make(gopay.BodyMap)
		bm.Set("type", firstNonEmpty(req.ReceiverType, "PERSONAL_OPENID")).
			Set("account", req.ReceiverAccount).
			Set("relation_type", firstNonEmpty(req.RelationType, "PARTNER"))
		if strings.TrimSpace(req.ReceiverName) != "" {
			bm.Set("name", req.ReceiverName)
		}
		if strings.TrimSpace(req.CustomRelation) != "" {
			bm.Set("custom_relation", req.CustomRelation)
		}
		if wc.SubMchID != "" {
			bm.Set("sub_mchid", wc.SubMchID)
		}

		res, err := client.V3ProfitShareAddReceiver(ctx, bm)
		if err != nil {
			return nil, err
		}
		if res.Code != wechat.Success {
			return nil, fmt.Errorf("wechat add receiver error: %s", res.Error)
		}
		return toMap(res.Response)
	case "alipay":
		client, err := s.GetAlipayClient(config)
		if err != nil {
			return nil, err
		}

		receiver := map[string]any{
			"type":    firstNonEmpty(req.IdentityType, req.ReceiverType, "userId"),
			"account": req.ReceiverAccount,
		}
		if strings.TrimSpace(req.ReceiverName) != "" {
			receiver["name"] = req.ReceiverName
		}
		if memo := firstNonEmpty(req.Memo, req.RelationType); memo != "" {
			receiver["memo"] = memo
		}

		bm := make(gopay.BodyMap)
		bm.Set("receiver_list", []map[string]any{receiver}).
			Set("out_request_no", firstNonEmpty(req.OutRequestNo, "P_BIND_"+time.Now().Format("20060102150405")))
		if strings.TrimSpace(req.AppAuthToken) != "" {
			bm.Set(alipayv3.HeaderAppAuthToken, req.AppAuthToken)
		}

		res, err := client.TradeRelationBind(ctx, bm)
		if err != nil {
			return nil, err
		}
		if res.StatusCode != 200 {
			return nil, fmt.Errorf("alipay relation bind error: %s", firstNonEmpty(res.ErrResponse.Message, fmt.Sprintf("status=%d", res.StatusCode)))
		}
		result, err := toMap(res)
		if err != nil {
			return nil, err
		}
		result["out_request_no"] = bm.GetString("out_request_no")
		return result, nil
	default:
		return nil, fmt.Errorf("unsupported gateway type: %s", config.GatewayType)
	}
}

func (s *Service) UnregisterSplitPartner(ctx context.Context, config *models.PaymentConfig, req SplitPartnerRequest) (map[string]any, error) {
	switch config.GatewayType {
	case "wechat":
		client, err := s.GetWechatClient(config)
		if err != nil {
			return nil, err
		}
		wc, err := s.parseWechatConfig(config)
		if err != nil {
			return nil, err
		}

		bm := make(gopay.BodyMap)
		bm.Set("type", firstNonEmpty(req.ReceiverType, "PERSONAL_OPENID")).
			Set("account", req.ReceiverAccount)
		if wc.SubMchID != "" {
			bm.Set("sub_mchid", wc.SubMchID)
		}

		res, err := client.V3ProfitShareDeleteReceiver(ctx, bm)
		if err != nil {
			return nil, err
		}
		if res.Code != wechat.Success {
			return nil, fmt.Errorf("wechat delete receiver error: %s", res.Error)
		}
		return toMap(res.Response)
	case "alipay":
		client, err := s.GetAlipayClient(config)
		if err != nil {
			return nil, err
		}

		receiver := map[string]any{
			"type":    firstNonEmpty(req.IdentityType, req.ReceiverType, "userId"),
			"account": req.ReceiverAccount,
		}
		if strings.TrimSpace(req.ReceiverName) != "" {
			receiver["name"] = req.ReceiverName
		}
		if memo := firstNonEmpty(req.Memo, req.RelationType); memo != "" {
			receiver["memo"] = memo
		}

		bm := make(gopay.BodyMap)
		bm.Set("receiver_list", []map[string]any{receiver}).
			Set("out_request_no", firstNonEmpty(req.OutRequestNo, "P_UNBIND_"+time.Now().Format("20060102150405")))
		if strings.TrimSpace(req.AppAuthToken) != "" {
			bm.Set(alipayv3.HeaderAppAuthToken, req.AppAuthToken)
		}

		res, err := client.TradeRelationUnbind(ctx, bm)
		if err != nil {
			return nil, err
		}
		if res.StatusCode != 200 {
			return nil, fmt.Errorf("alipay relation unbind error: %s", firstNonEmpty(res.ErrResponse.Message, fmt.Sprintf("status=%d", res.StatusCode)))
		}
		result, err := toMap(res)
		if err != nil {
			return nil, err
		}
		result["out_request_no"] = bm.GetString("out_request_no")
		return result, nil
	default:
		return nil, fmt.Errorf("unsupported gateway type: %s", config.GatewayType)
	}
}

func (s *Service) QuerySplitPartners(ctx context.Context, config *models.PaymentConfig, req SplitPartnerQueryRequest) (map[string]any, error) {
	if config.GatewayType != "alipay" {
		return nil, fmt.Errorf("partner relation query is only supported for alipay")
	}

	client, err := s.GetAlipayClient(config)
	if err != nil {
		return nil, err
	}

	bm := make(gopay.BodyMap)
	if req.CurrentPageNum > 0 {
		bm.Set("current_page_num", req.CurrentPageNum)
	}
	if req.CurrentPageSize > 0 {
		bm.Set("current_page_size", req.CurrentPageSize)
	}
	if strings.TrimSpace(req.AppAuthToken) != "" {
		bm.Set(alipayv3.HeaderAppAuthToken, req.AppAuthToken)
	}

	res, err := client.TradeRelationBatchQuery(ctx, bm)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("alipay relation batch query error: %s", firstNonEmpty(res.ErrResponse.Message, fmt.Sprintf("status=%d", res.StatusCode)))
	}
	return toMap(res)
}

func (s *Service) QuerySplitPartnerRate(ctx context.Context, config *models.PaymentConfig, req SplitPartnerRateQueryRequest) (map[string]any, error) {
	if config.GatewayType != "alipay" {
		return nil, fmt.Errorf("royalty rate query is only supported for alipay")
	}

	client, err := s.GetAlipayClient(config)
	if err != nil {
		return nil, err
	}

	bm := make(gopay.BodyMap)
	bm.Set("out_request_no", req.OutRequestNo)
	if strings.TrimSpace(req.AppAuthToken) != "" {
		bm.Set(alipayv3.HeaderAppAuthToken, req.AppAuthToken)
	}

	res, err := client.TradeRoyaltyRateQuery(ctx, bm)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("alipay royalty rate query error: %s", firstNonEmpty(res.ErrResponse.Message, fmt.Sprintf("status=%d", res.StatusCode)))
	}
	return toMap(res)
}

func (s *Service) ExecuteProfitShare(ctx context.Context, config *models.PaymentConfig, req ProfitShareRequest) (*ProfitShareExecutionResult, error) {
	merchantOrderNo := firstNonEmpty(req.MerchantOrderNo, "S_"+time.Now().Format("20060102150405"))

	switch config.GatewayType {
	case "wechat":
		client, err := s.GetWechatClient(config)
		if err != nil {
			return nil, err
		}
		wc, err := s.parseWechatConfig(config)
		if err != nil {
			return nil, err
		}

		bm := make(gopay.BodyMap)
		bm.Set("transaction_id", req.GatewayTransactionID).
			Set("out_order_no", merchantOrderNo).
			Set("receivers", req.SplitDetails).
			Set("unfreeze_unsplit", true)
		if wc.SubMchID != "" {
			bm.Set("sub_mchid", wc.SubMchID)
		}

		res, err := client.V3ProfitShareOrder(ctx, bm)
		if err != nil {
			return nil, err
		}
		if res.Code != wechat.Success {
			return nil, fmt.Errorf("wechat split error: %s", res.Error)
		}
		raw, err := toMap(res.Response)
		if err != nil {
			return nil, err
		}
		return &ProfitShareExecutionResult{
			MerchantOrderNo: merchantOrderNo,
			GatewayOrderID:  res.Response.OrderId,
			Status:          res.Response.State,
			Raw:             raw,
		}, nil
	case "alipay":
		client, err := s.GetAlipayClient(config)
		if err != nil {
			return nil, err
		}

		bm := make(gopay.BodyMap)
		bm.Set("out_request_no", merchantOrderNo).
			Set("trade_no", req.GatewayTransactionID).
			Set("royalty_parameters", req.SplitDetails)
		if strings.TrimSpace(req.AppAuthToken) != "" {
			bm.Set(alipayv3.HeaderAppAuthToken, req.AppAuthToken)
		}

		res, err := client.TradeOrderSettle(ctx, bm)
		if err != nil {
			return nil, err
		}
		if res.StatusCode != 200 {
			return nil, fmt.Errorf("alipay settle error: %s", firstNonEmpty(res.ErrResponse.Message, fmt.Sprintf("status=%d", res.StatusCode)))
		}
		raw, err := toMap(res)
		if err != nil {
			return nil, err
		}
		return &ProfitShareExecutionResult{
			MerchantOrderNo: merchantOrderNo,
			GatewayOrderID:  firstNonEmpty(res.SettleNo, res.TradeNo),
			Status:          "PROCESSING",
			Raw:             raw,
		}, nil
	default:
		return nil, fmt.Errorf("unsupported gateway type: %s", config.GatewayType)
	}
}

func (s *Service) QueryProfitShare(ctx context.Context, config *models.PaymentConfig, req ProfitShareQueryRequest) (map[string]any, error) {
	switch config.GatewayType {
	case "wechat":
		client, err := s.GetWechatClient(config)
		if err != nil {
			return nil, err
		}
		wc, err := s.parseWechatConfig(config)
		if err != nil {
			return nil, err
		}
		bm := make(gopay.BodyMap)
		if wc.SubMchID != "" {
			bm.Set("sub_mchid", wc.SubMchID)
		}
		res, err := client.V3ProfitShareOrderQuery(ctx, req.MerchantOrderNo, bm)
		if err != nil {
			return nil, err
		}
		if res.Code != wechat.Success {
			return nil, fmt.Errorf("wechat split query error: %s", res.Error)
		}
		return toMap(res.Response)
	case "alipay":
		client, err := s.GetAlipayClient(config)
		if err != nil {
			return nil, err
		}
		bm := make(gopay.BodyMap)
		if strings.TrimSpace(req.MerchantOrderNo) != "" {
			bm.Set("out_request_no", req.MerchantOrderNo)
		}
		if strings.TrimSpace(req.GatewayTransactionID) != "" {
			bm.Set("trade_no", req.GatewayTransactionID)
		}
		if strings.TrimSpace(req.AppAuthToken) != "" {
			bm.Set(alipayv3.HeaderAppAuthToken, req.AppAuthToken)
		}

		res, err := client.TradeOrderSettleQuery(ctx, bm)
		if err != nil {
			return nil, err
		}
		if res.StatusCode != 200 {
			return nil, fmt.Errorf("alipay settle query error: %s", firstNonEmpty(res.ErrResponse.Message, fmt.Sprintf("status=%d", res.StatusCode)))
		}
		return toMap(res)
	default:
		return nil, fmt.Errorf("unsupported gateway type: %s", config.GatewayType)
	}
}

func (s *Service) ReturnProfitShare(ctx context.Context, config *models.PaymentConfig, req ProfitShareReturnRequest) (map[string]any, error) {
	if config.GatewayType != "wechat" {
		return nil, fmt.Errorf("profit share return is only supported for wechat")
	}

	client, err := s.GetWechatClient(config)
	if err != nil {
		return nil, err
	}
	wc, err := s.parseWechatConfig(config)
	if err != nil {
		return nil, err
	}

	bm := make(gopay.BodyMap)
	bm.Set("out_order_no", req.MerchantOrderNo).
		Set("out_return_no", req.MerchantReturnNo).
		Set("amount", paymentAmountMinorUnits(req.Amount)).
		Set("description", req.Description)
	if strings.TrimSpace(req.ReceiverAccount) != "" {
		bm.Set("return_mchid", req.ReceiverAccount)
	}
	if wc.SubMchID != "" {
		bm.Set("sub_mchid", wc.SubMchID)
	}

	res, err := client.V3ProfitShareReturn(ctx, bm)
	if err != nil {
		return nil, err
	}
	if res.Code != wechat.Success {
		return nil, fmt.Errorf("wechat split return error: %s", res.Error)
	}
	return toMap(res.Response)
}

func (s *Service) QueryProfitShareReturn(ctx context.Context, config *models.PaymentConfig, req ProfitShareReturnQueryRequest) (map[string]any, error) {
	if config.GatewayType != "wechat" {
		return nil, fmt.Errorf("profit share return query is only supported for wechat")
	}

	client, err := s.GetWechatClient(config)
	if err != nil {
		return nil, err
	}
	wc, err := s.parseWechatConfig(config)
	if err != nil {
		return nil, err
	}

	bm := make(gopay.BodyMap)
	if strings.TrimSpace(req.MerchantOrderNo) != "" {
		bm.Set("out_order_no", req.MerchantOrderNo)
	}
	if wc.SubMchID != "" {
		bm.Set("sub_mchid", wc.SubMchID)
	}

	res, err := client.V3ProfitShareReturnResult(ctx, req.MerchantReturnNo, bm)
	if err != nil {
		return nil, err
	}
	if res.Code != wechat.Success {
		return nil, fmt.Errorf("wechat split return query error: %s", res.Error)
	}
	return toMap(res.Response)
}

func (s *Service) UnfreezeProfitShare(ctx context.Context, config *models.PaymentConfig, req ProfitShareUnfreezeRequest) (map[string]any, error) {
	if config.GatewayType != "wechat" {
		return nil, fmt.Errorf("profit share unfreeze is only supported for wechat")
	}

	client, err := s.GetWechatClient(config)
	if err != nil {
		return nil, err
	}
	wc, err := s.parseWechatConfig(config)
	if err != nil {
		return nil, err
	}

	bm := make(gopay.BodyMap)
	bm.Set("transaction_id", req.GatewayTransactionID).
		Set("out_order_no", req.MerchantOrderNo).
		Set("description", firstNonEmpty(req.Description, "finish profit share"))
	if wc.SubMchID != "" {
		bm.Set("sub_mchid", wc.SubMchID)
	}

	res, err := client.V3ProfitShareOrderUnfreeze(ctx, bm)
	if err != nil {
		return nil, err
	}
	if res.Code != wechat.Success {
		return nil, fmt.Errorf("wechat split unfreeze error: %s", res.Error)
	}
	return toMap(res.Response)
}

func (s *Service) QueryProfitShareUnsplitAmount(ctx context.Context, config *models.PaymentConfig, req ProfitShareUnsplitAmountRequest) (map[string]any, error) {
	switch config.GatewayType {
	case "wechat":
		client, err := s.GetWechatClient(config)
		if err != nil {
			return nil, err
		}
		res, err := client.V3ProfitShareUnsplitAmount(ctx, req.GatewayTransactionID)
		if err != nil {
			return nil, err
		}
		if res.Code != wechat.Success {
			return nil, fmt.Errorf("wechat unsplit amount query error: %s", res.Error)
		}
		return toMap(res.Response)
	case "alipay":
		client, err := s.GetAlipayClient(config)
		if err != nil {
			return nil, err
		}

		bm := make(gopay.BodyMap)
		bm.Set("trade_no", req.GatewayTransactionID)
		if strings.TrimSpace(req.AppAuthToken) != "" {
			bm.Set(alipayv3.HeaderAppAuthToken, req.AppAuthToken)
		}

		res, err := client.TradeOrderOnSettleQuery(ctx, bm)
		if err != nil {
			return nil, err
		}
		if res.StatusCode != 200 {
			return nil, fmt.Errorf("alipay on-settle query error: %s", firstNonEmpty(res.ErrResponse.Message, fmt.Sprintf("status=%d", res.StatusCode)))
		}
		return toMap(res)
	default:
		return nil, fmt.Errorf("unsupported gateway type: %s", config.GatewayType)
	}
}
