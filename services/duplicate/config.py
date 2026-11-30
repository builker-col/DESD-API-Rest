import os

class Config:    
    DEBUG = False
    # RabbitMQ configuration
    RABBITMQ_HOST = os.getenv('RABBITMQ_HOST', 'rabbitmq')
    RABBITMQ_USER = os.getenv('RABBITMQ_USER', 'user')
    RABBITMQ_PASS = os.getenv('RABBITMQ_PASS', 'password')
    QUEUE_NAME = os.getenv('QUEUE_NAME', 'queue_dude')

    # Database configuration
    DB_ENGINE = os.getenv('DB_ENGINE', '').strip().lower() or 'postgres'
    POSTGRES_URI = os.getenv('POSTGRES_URI', '').strip()
    SQLSERVER_ODBC_URI = os.getenv('SQLSERVER_ODBC_URI', '').strip()