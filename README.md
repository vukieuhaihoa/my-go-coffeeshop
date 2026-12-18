# my-go-coffeeshop

## Một order đi qua các service như thế nào

```mermaid
sequenceDiagram
    participant C as client
    participant Co as counter
    participant B as barista
    participant K as kitchen

    C->>Co: PlaceOrder (LATTE, CROISSANT)
    Note over Co: lưu order "placed", hai món "pending"
    Co-->>B: BaristaOrdered (LATTE)
    Co-->>K: KitchenOrdered (CROISSANT)
    Co->>C: order_id
    par barista và kitchen làm cùng lúc
        Note over B: pha, ghi vào barista.drinks
        B-->>Co: DrinkReady
    and
        Note over K: nướng, ghi vào kitchen.foods
        K-->>Co: FoodReady
    end
    Note over Co: món cuối xong thì order "fulfilled"
```

Nét liền là gọi gRPC, nét đứt là event qua RabbitMQ.

Đây là một **choreography saga**: không service nào điều khiển cả chuỗi. Mỗi service nghe event của mình, làm phần việc của mình, rồi gửi event cho bước sau. Mỗi service chỉ đọc và ghi schema của chính nó (`counter`, `barista`, `kitchen`).

Chưa có bước bù trừ: nếu kitchen không làm được món, order sẽ đứng ở `placed` mãi.
