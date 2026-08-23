import grpc
from concurrent import futures
import uuid
import time

from grpc_health.v1 import health, health_pb2, health_pb2_grpc
from grpc_reflection.v1alpha import reflection

from generated import bookstore_pb2
from generated import bookstore_pb2_grpc


class BookStoreServicer(bookstore_pb2_grpc.BookStoreServicer):
    def __init__(self):
        self.books = {}
        self._seed_data()

    def _seed_data(self):
        seed_books = [
            ("The Pragmatic Programmer", "David Thomas", 1999, 49.99, ["programming", "career"]),
            ("Designing Data-Intensive Applications", "Martin Kleppmann", 2017, 44.99, ["distributed-systems", "databases"]),
            ("Clean Code", "Robert C. Martin", 2008, 39.99, ["programming", "software-engineering"]),
            ("Site Reliability Engineering", "Betsy Beyer", 2016, 54.99, ["devops", "infrastructure"]),
            ("The Art of Computer Programming", "Donald Knuth", 1968, 79.99, ["algorithms", "cs-theory"]),
        ]

        for title, author, year, price, tags in seed_books:
            book_id = str(uuid.uuid4())[:8]
            self.books[book_id] = bookstore_pb2.Book(
                id=book_id, title=title, author=author,
                year=year, price=price, tags=tags,
            )

    def GetBook(self, request, context):
        book = self.books.get(request.id)
        if book is None:
            context.set_code(grpc.StatusCode.NOT_FOUND)
            context.set_details(f"Book with id '{request.id}' not found")
            return bookstore_pb2.Book()
        return book

    def AddBook(self, request, context):
        if not request.title or not request.author:
            context.set_code(grpc.StatusCode.INVALID_ARGUMENT)
            context.set_details("Title and author are required")
            return bookstore_pb2.AddBookResponse(success=False)

        book_id = str(uuid.uuid4())[:8]
        new_book = bookstore_pb2.Book(
            id=book_id, title=request.title, author=request.author,
            year=request.year, price=request.price, tags=list(request.tags),
        )
        self.books[book_id] = new_book
        print(f"[SERVER] Added book: {request.title} (id={book_id})")
        return bookstore_pb2.AddBookResponse(success=True, book=new_book)

    def ListBooks(self, request, context):
        return bookstore_pb2.ListBooksResponse(
            books=list(self.books.values())
        )

    def SearchBooks(self, request, context):
        """Server Streaming RPC: Search books by query string.
        Results are streamed back one at a time with a simulated delay
        to demonstrate the streaming behavior.
        """
        query = request.query.lower()
        print(f"[SERVER] Searching for: '{query}'")

        for book in self.books.values():
            searchable = f"{book.title} {book.author} {' '.join(book.tags)}".lower()
            if query in searchable:
                print(f"[SERVER] Streaming result: {book.title}")
                time.sleep(0.5)
                yield book

        print(f"[SERVER] Search complete for '{query}'")


class LoggingInterceptor(grpc.ServerInterceptor):
    def intercept_service(self, continuation, handler_call_details):
        print(f"[INTERCEPTOR] Method called: {handler_call_details.method}")
        return continuation(handler_call_details)

def serve():
    server = grpc.server(
        futures.ThreadPoolExecutor(max_workers=10),
        interceptors=[LoggingInterceptor()]
    )

    bookstore_pb2_grpc.add_BookStoreServicer_to_server(
        BookStoreServicer(), 
        server
    )

    health_servicer = health.HealthServicer()
    health_pb2_grpc.add_HealthServicer_to_server(
        health_servicer,
        server
    )
    health_servicer.set("bookstore.BookStore", health_pb2.HealthCheckResponse.SERVING)

    service_names = (
        bookstore_pb2.DESCRIPTOR.services_by_name["BookStore"].full_name,
        reflection.SERVICE_NAME,
    )

    reflection.enable_server_reflection(
        service_names,
        server
    )

    server.add_insecure_port('[::]:50051')
    server.start()
    print("Bookstore gRPC server running on port 50051...")
    print("Press Ctrl+C to stop\n")

    try:
        server.wait_for_termination()
    except KeyboardInterrupt:
        print("\nShutting down server...")
        server.stop(grace=5)

if __name__ == "__main__":
    serve()