# my-go-coffeeshop

Một quán cà phê viết bằng Go: sáu service nói chuyện với nhau qua gRPC và RabbitMQ, và một trang web để đặt món. Viết lại từ đầu, theo [thangchung/go-coffeeshop](https://github.com/thangchung/go-coffeeshop).

## Chạy

Cần Docker. Lần đầu, tạo file `.env` từ file mẫu rồi đổi mật khẩu Postgres trong đó:

```bash
cp .env.example .env
docker compose up -d --build
```

Mở http://localhost:8888, chọn món, bấm **SUBMIT**, rồi **PROCEED**. Bấm biểu tượng thứ hai ở cột bên trái để xem các order và trạng thái của chúng. Khoảng 3 giây sau khi đặt, order chuyển sang `ORDER_STATUS_FULFILLED`.

Kiểm tra cả hệ thống bằng một test, khi mọi service đang chạy:

```bash
make test-e2e
```

## Các service

| Service | Cổng trên máy | Làm gì |
|---|---|---|
| web | 8888 (HTTP) | Gửi trang bán hàng (HTML, CSS, JS) cho trình duyệt |
| proxy | 5000 (HTTP) | Nhận REST/JSON từ trình duyệt, gọi product và counter bằng gRPC |
| product | 5001 (gRPC) | Menu và giá |
| counter | 5002 (gRPC) | Nhận order, giữ trạng thái order và từng món |
| barista | không mở | Pha đồ uống |
| kitchen | không mở | Làm đồ ăn |
| postgres | 5432 | Mỗi service một schema: `counter`, `barista`, `kitchen` |
| rabbitmq | 5672, 15672 (trang quản trị) | Chuyển event giữa các service |

```mermaid
flowchart LR
    browser([trình duyệt])
    subgraph compose [docker compose]
        web
        proxy
        product
        counter
        barista
        kitchen
        rabbitmq[(RabbitMQ)]
        postgres[(Postgres)]
    end
    browser -->|"tải trang: HTML, JS"| web
    browser -->|"gọi API: REST, JSON"| proxy
    proxy -->|gRPC| product
    proxy -->|gRPC| counter
    counter -->|gRPC| product
    counter <-->|event| rabbitmq
    rabbitmq <-->|event| barista
    rabbitmq <-->|event| kitchen
    counter --> postgres
    barista --> postgres
    kitchen --> postgres
```

Trình duyệt tải trang từ web, rồi **tự** gọi proxy. Web không gọi service nào khác. Vì trang và proxy khác cổng (8888 và 5000), proxy phải cho phép origin `http://localhost:8888` (CORS, xem `CORS_ALLOWED_ORIGINS` trong `docker-compose.yml`).

## Một order đi qua các service như thế nào

```mermaid
sequenceDiagram
    participant C as client
    participant Co as counter
    participant R as relay trong counter
    participant B as barista
    participant K as kitchen

    C->>Co: PlaceOrder (LATTE, CROISSANT)
    Note over Co: một transaction ghi order "placed", hai món "pending" và hai event vào outbox
    Co->>C: order_id
    R-->>B: BaristaOrdered (LATTE)
    R-->>K: KitchenOrdered (CROISSANT)
    Note over R: RabbitMQ xác nhận từng message, relay mới đánh dấu đã gửi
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

`PlaceOrder` không gửi event lên RabbitMQ. Nó ghi các event vào bảng `counter.outbox`, **trong cùng transaction** với order, rồi trả `order_id`. Một relay chạy nền trong counter đọc các dòng chưa gửi, gửi từng message, chờ RabbitMQ xác nhận, rồi mới đánh dấu `sent_at`. RabbitMQ tắt thì `PlaceOrder` vẫn trả OK, và các event nằm chờ tới khi RabbitMQ chạy lại. Relay có thể gửi một message hai lần (gửi xong mà chết trước khi kịp đánh dấu), nên mỗi message mang một `MessageId` cố định: ID của dòng outbox.

Đây là một **choreography saga**: không service nào điều khiển cả chuỗi. Mỗi service nghe event của mình, làm phần việc của mình, rồi gửi event cho bước sau. Mỗi service chỉ đọc và ghi schema của chính nó (`counter`, `barista`, `kitchen`).

Chưa có bước bù trừ: nếu kitchen không làm được món, order sẽ đứng ở `placed` mãi.

## Nguồn tham khảo

Trang web trong `internal/web/ui` lấy từ [thangchung/go-coffeeshop](https://github.com/thangchung/go-coffeeshop) (giấy phép MIT, xem `internal/web/ui/LICENSE`), có sửa để gọi API của repo này.