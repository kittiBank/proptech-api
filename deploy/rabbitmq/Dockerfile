# RabbitMQ with the delayed-message exchange plugin (x-delayed-message), used by proptech.delayed.
# Plugin 4.2.x supports RabbitMQ 4.2.x only: bump both together.
FROM rabbitmq:4.2.9-management-alpine

ARG DELAYED_PLUGIN_VERSION=4.2.0
ADD --chmod=644 \
    --checksum=sha256:f168b2c09810cde3726961d31f38e3408e6a7fbff3929908d6f962061d8e70a1 \
    https://github.com/rabbitmq/rabbitmq-delayed-message-exchange/releases/download/v${DELAYED_PLUGIN_VERSION}/rabbitmq_delayed_message_exchange-${DELAYED_PLUGIN_VERSION}.ez \
    /opt/rabbitmq/plugins/

RUN rabbitmq-plugins enable --offline rabbitmq_delayed_message_exchange rabbitmq_prometheus
