package auth

// Permission names. "*" grants everything inside the merchant.
const (
	PermMerchantManage = "merchant.manage"
	PermBranchManage   = "branch.manage"
	PermStaffManage    = "staff.manage"
	PermMenuManage     = "menu.manage"
	PermMenuView       = "menu.view"
	PermOrderCreate    = "order.create"
	PermOrderView      = "order.view"
	PermOrderVoid      = "order.void"
	PermDiscount       = "discount.apply"
	PermPaymentTake    = "payment.take"
	PermPaymentRefund  = "payment.refund"
	PermShiftManage    = "shift.manage"
	PermKDS            = "kds.use"
	PermInventory      = "inventory.manage"
	PermReports        = "reports.view"
	PermAuditView      = "audit.view"
	PermPrinters       = "printer.manage"
	PermMarketing      = "marketing.manage"
	PermReservation    = "reservation.manage"
	PermMessaging      = "messaging.use"
	PermReviews        = "reviews.manage"
	PermFinance        = "finance.view"
	PermIntegrations   = "integrations.manage"
	PermAI             = "ai.use"
	PermWebsite        = "website.manage"
	PermInsights       = "insights.view"
	PermBilling        = "billing.view"
	PermEInvoice       = "einvoice.manage"
	PermSupport        = "support.create"
	PermGiftManage     = "giftcard.manage"
	PermGiftRedeem     = "giftcard.redeem"
	PermSubManage      = "subscription.manage"
	PermSubRedeem      = "subscription.redeem"
	PermCatering       = "catering.manage"
	PermRecruitment    = "recruitment.manage"
	PermSurplus        = "surplus.manage"
	PermSurplusCollect = "surplus.collect"
	PermProcurement    = "procurement.manage"
)

var AllPerms = []string{PermMerchantManage, PermBranchManage, PermStaffManage, PermMenuManage, PermMenuView,
	PermOrderCreate, PermOrderView, PermOrderVoid, PermDiscount, PermPaymentTake, PermPaymentRefund,
	PermShiftManage, PermKDS, PermInventory, PermReports, PermAuditView, PermPrinters, PermMarketing, PermReservation, PermMessaging, PermReviews, PermFinance, PermIntegrations, PermAI, PermWebsite, PermInsights, PermBilling, PermEInvoice, PermSupport, PermGiftManage, PermGiftRedeem, PermSubManage, PermSubRedeem, PermCatering, PermRecruitment, PermSurplus, PermSurplusCollect, PermProcurement}

// SystemRoles are created for every merchant.
var SystemRoles = map[string][]string{
	"owner": {"*"},
	"manager": {PermBranchManage, PermStaffManage, PermMenuManage, PermMenuView, PermOrderCreate, PermOrderView,
		PermOrderVoid, PermDiscount, PermPaymentTake, PermPaymentRefund, PermShiftManage, PermKDS, PermInventory,
		PermReports, PermAuditView, PermPrinters, PermMarketing, PermReservation, PermMessaging, PermReviews, PermFinance, PermIntegrations, PermAI, PermWebsite, PermInsights, PermBilling, PermEInvoice, PermSupport, PermGiftManage, PermGiftRedeem, PermSubManage, PermSubRedeem, PermCatering, PermRecruitment, PermSurplus, PermSurplusCollect, PermProcurement},
	"cashier": {PermMenuView, PermOrderCreate, PermOrderView, PermPaymentTake, PermShiftManage, PermReservation, PermMessaging, PermGiftRedeem, PermSubRedeem, PermSurplusCollect},
	"kitchen": {PermMenuView, PermOrderView, PermKDS},
}
