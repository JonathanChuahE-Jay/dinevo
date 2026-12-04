export interface RestaurantSummary {
  merchant_id: string; branch_id: string; name: string; branch_name: string; address: string; description: string;
  cuisines: string[]; price_level: number; halal_status: string; distance_km?: number; rating: number; review_count: number;
  sponsored: boolean; bookings_enabled: boolean; matched_dish?: string; logo_url?: string;
}
export interface RestaurantDetail { restaurant: RestaurantSummary; opening_hours: unknown }
export interface AllergenCheck { verdict: string; matched?: string[]; message: string }
export interface DishView { id: string; name: string; price_cents: number; dietary: string[]; allergen: AllergenCheck; description?: string }
export interface MenuResponse { dishes: DishView[]; disclaimer: string }
export interface DishRow {
  id: string; name: string; description: string; price_cents: number; dietary: string[]; allergen_status: string;
  allergens: string[]; cross_contact: string[]; merchant_id: string; branch_id: string; restaurant: string;
}
export interface DishExplain {
  name: string; description: string; ingredients: string; dietary: string[]; allergen: AllergenCheck;
  allergen_status: string; allergens: string[]; cross_contact: string[]; translation?: { name?: string; description?: string } | null;
}
export interface AssistantReply { answer: string; dishes: DishView[]; disclaimer: string }
export interface Review { id: string; rating: number; body: string; reply: string; author: string; created_at: string }

export interface Slot { starts_at: string; remaining_covers: number }
export interface Availability { enabled: boolean; slots: Slot[]; deposit_per_head_cents?: number; duration_min?: number }
export interface Reservation {
  id: string; branch_id: string; guest_name: string; guest_phone: string; party_size: number; starts_at: string; duration_min: number;
  status: string; deposit_cents: number; deposit_status: string; notes: string; manage_token?: string; restaurant?: string;
}
export interface WaitEntry { id: string; ticket_no: number; guest_name: string; party_size: number; status: string; position: number; eta_minutes: number; token?: string }

export interface LoyaltyCard { merchant_id: string; restaurant: string; points: number; stamps: number; tier: string; stamp_target: number; point_value_cents: number }
export interface Voucher { code: string; description: string; kind: string; value: number; min_spend_cents: number; expires_at: string | null; restaurant: string }
export interface GiftCard { id: string; merchant_id: string; restaurant: string; code_last4: string; initial_cents: number; balance_cents: number; status: string; expires_at: string | null }
export interface Plan { id: string; name: string; price_cents: number; meals_per_period: number; max_meal_value_cents: number; period_days: number }
export interface Subscription { id: string; merchant_id: string; restaurant: string; plan: string; status: string; credits: number; max_meal_value_cents: number; period_end: string }
export interface SurplusOffer {
  id: string; branch_id: string; title: string; description: string; original_cents: number; price_cents: number; qty_left: number;
  pickup_from: string; pickup_until: string; restaurant: string;
}
export interface SurplusClaim { id: string; title: string; restaurant: string; qty: number; amount_cents: number; status: string; pickup_code: string; pickup_until: string }
export interface CateringPackage { id: string; name: string; description: string; price_per_head_cents: number; min_pax: number; max_pax: number; lead_days: number }
export interface CateringRequest {
  id: string; kind: string; package_id: string | null; event_at: string; pax: number; contact_name: string; notes: string;
  quote_cents: number | null; deposit_cents: number; deposit_status: string; status: string; restaurant?: string;
}
export interface Job { id: string; title: string; description: string; employment_type: string; pay_min_cents: number | null; pay_max_cents: number | null; closes_at: string | null; restaurant: string }

export interface Recommendation {
  dish_id?: string; dish: string; price_cents: number; restaurant: string; branch_id: string; distance_km?: number; score: number; reasons: string[]; allergen: AllergenCheck;
}
export interface GroupMatch { restaurant: string; branch_id: string; dishes: string[]; per_member_options: number[]; everyone_covered: boolean }

export interface Conversation { id: string; merchant_id: string; restaurant: string; subject: string; status: string; unread: number; last_message_at: string }
export interface Message { id: number; sender_kind: string; body: string; created_at: string }
